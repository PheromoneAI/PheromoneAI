package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// RunWait handles POST /api/v1/agents/:id/runs/wait. It writes the pending run
// row, then subscribes to the run's event stream and returns as soon as the end
// event arrives (the Worker emits it on terminal status). The end event's
// payload carries status / output / token counts. If no end event arrives
// within waitTimeout, the handler returns 504 run_timeout (the run row is
// retained so the worker can keep executing).
func (h *Handler) RunWait(c *gin.Context) {
	agentID := agentID(c)
	req, ok := validateRunRequest(c)
	if !ok {
		return
	}

	res, err := h.creator.CreateRun(c.Request.Context(), run.CreateRunInput{
		AgentID:    agentID,
		ThreadID:   req.ThreadID,
		Input:      req.Input,
		Source:     run.SourceAPI,
		ClientIP:   c.ClientIP(),
		ClientUA:   c.Request.UserAgent(),
		AuthMethod: authMethod(c),
	}.WithQuota(quotaFields(c)))
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	final, status := h.waitForEnd(c.Request.Context(), res.RunID)
	switch status {
	case waitStatusTerminal:
		respond(c, http.StatusOK, runResponse{RunResult: final})
	case waitStatusTimeout:
		httperr.Respond(c, run.ErrRunTimeout.WithDetail("run_id", res.RunID))
	case waitStatusCanceled:
		// Client disconnected; no response to write.
	}
}

// waitStatus is the outcome of waitForEnd.
type waitStatus int

const (
	waitStatusTerminal waitStatus = iota // end event received
	waitStatusTimeout                    // deadline exceeded
	waitStatusCanceled                   // ctx canceled (client disconnect)
)

// endData is the payload the Worker writes to the end event (runner.go):
// status / output / duration_ms / input_tokens / output_tokens / total_tokens.
type endData struct {
	Status       string          `json:"status"`
	Output       json.RawMessage `json:"output"`
	InputTokens  int32           `json:"input_tokens"`
	OutputTokens int32           `json:"output_tokens"`
	TotalTokens  int32           `json:"total_tokens"`
}

// waitForEnd subscribes to the run's event stream and blocks until the end
// event arrives, the deadline (waitTimeout) expires, or the context is canceled.
// The end event's payload is parsed into a RunResult. Unlike RunStream, wait
// does not write SSE; it only drains the channel for the terminal event.
func (h *Handler) waitForEnd(ctx context.Context, runID string) (run.RunResult, waitStatus) {
	// A fresh subscribe (empty lastEventID) so we see the end event the Worker
	// emits. Subscribe may return ErrEventLogExpired only for a non-empty
	// lastEventID, which we never pass here; treat any other error as a timeout
	// fallback so the client retries rather than caching a transient failure.
	ch, err := h.subscriber.Subscribe(ctx, runID, "")
	if err != nil {
		return run.RunResult{}, waitStatusTimeout
	}

	deadline := time.NewTimer(h.waitTimeout)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return run.RunResult{}, waitStatusCanceled
		case <-deadline.C:
			return run.RunResult{}, waitStatusTimeout
		case ev, ok := <-ch:
			if !ok {
				// Channel closed without an end event we recognized (e.g. reconnect
				// exhausted). Treat as timeout so the client re-issues the request;
				// the run row still exists for a later GET.
				return run.RunResult{}, waitStatusTimeout
			}
			if ev.EventType == streambridge.EventTypeEnd {
				return endToResult(runID, ev.Data), waitStatusTerminal
			}
		}
	}
}

// endToResult maps the end event payload to a RunResult. The Worker is the
// source of truth for status/output/tokens; missing fields default to zero.
func endToResult(runID string, data []byte) run.RunResult {
	r := run.RunResult{RunID: runID}
	var ed endData
	if err := json.Unmarshal(data, &ed); err != nil {
		return r
	}
	r.Status = ed.Status
	r.Output = ed.Output
	r.InputTokens = ed.InputTokens
	r.OutputTokens = ed.OutputTokens
	r.TotalTokens = ed.TotalTokens
	return r
}
