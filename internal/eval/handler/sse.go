package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// evalProgressChannel is the Redis Pub/Sub channel name for an eval run's progress.
func evalProgressChannel(evalRunID string) string { return "eval:" + evalRunID + ":progress" }

// progressEnvelope mirrors the JSON the worker's redisProgressPublisher emits:
// {"event":<type>,"data":<raw data payload>}.
type progressEnvelope struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// evalRunEvents streams eval progress as SSE. If the run is already terminal,
// it synthesizes a completed event from the DB and closes immediately (no
// Pub/Sub subscription — avoids an infinite wait on a finished run).
func (h *Handler) evalRunEvents(c *gin.Context) {
	run, err := h.store.GetEvalRun(c.Request.Context(), c.Param("rid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	if run.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrEvalRunNotFound))
		return
	}

	// Terminal run: synthesize completed + close.
	if isTerminalEvalStatus(run.Status) {
		writeSSEHeader(c)
		totalCases := run.PassedTestCases + run.FailedTestCases + run.ErrorTestCases
		passRate := 0.0
		if totalCases > 0 {
			passRate = float64(run.PassedTestCases) / float64(totalCases)
		}
		payload, _ := json.Marshal(map[string]any{
			"pass_rate": passRate, "total_tokens": run.TotalTokens, "total_duration_ms": run.TotalDurationMs,
		})
		writeSSEEvent(c.Writer, eval.ProgressCompleted, payload)
		return
	}

	if h.rdb == nil {
		// No Redis (e.g. test): return 503 so the client knows live progress is off.
		httperr.Respond(c, httperr.New(http.StatusServiceUnavailable, "progress_unavailable", "live progress is not available"))
		return
	}

	writeSSEHeader(c)
	ctx := c.Request.Context()
	pubsub := h.rdb.Subscribe(ctx, evalProgressChannel(run.EvalRunID))
	defer func() { _ = pubsub.Close() }()

	msgCh := pubsub.Channel()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			writeSSEComment(c.Writer, ": heartbeat\n")
		case msg, ok := <-msgCh:
			if !ok {
				return
			}
			var env progressEnvelope
			if err := json.Unmarshal([]byte(msg.Payload), &env); err != nil {
				continue
			}
			writeSSEEvent(c.Writer, env.Event, env.Data)
			if env.Event == eval.ProgressCompleted || env.Event == eval.ProgressError {
				return
			}
		}
	}
}

func isTerminalEvalStatus(s string) bool {
	return s == eval.RunStatusCompleted || s == eval.RunStatusFailed || s == eval.RunStatusCancelled
}

func writeSSEHeader(c *gin.Context) {
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
}

func writeSSEEvent(w io.Writer, event string, data []byte) {
	_, _ = fmt.Fprintf(w, "event: %s\n", event)
	// SSE spec: split multi-line data across multiple data: lines.
	for _, line := range splitLines(string(data)) {
		_, _ = fmt.Fprintf(w, "data: %s\n", line)
	}
	_, _ = fmt.Fprint(w, "\n")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func writeSSEComment(w io.Writer, s string) {
	_, _ = fmt.Fprint(w, s)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	lines = append(lines, s[start:])
	return lines
}
