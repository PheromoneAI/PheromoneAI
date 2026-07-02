package handler

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/gateway/sse"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// RunStream handles POST /api/v1/agents/:id/runs/stream. It writes the pending
// run row, then forwards the Worker's execution events over SSE: a pending
// frame first, then real token/thinking/tool_call events until the end event
// closes the connection. Last-Event-ID resumes a dropped connection.
//
// On client disconnect (ctx done) the handler returns immediately; the pending
// run row is retained so the worker keeps executing and the client can poll
// GET /runs/:rid. A Last-Event-ID pointing at a TTL-expired Stream surfaces as
// 410 event_log_expired before the SSE upgrade so the client falls back to REST.
func (h *Handler) RunStream(c *gin.Context) {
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

	pending, _ := json.Marshal(pendingEvent{RunID: res.RunID})
	if err := sse.ServeSSE(c, sse.StreamConfig{
		Subscriber:   h.subscriber,
		RunID:        res.RunID,
		LastEventID:  c.GetHeader("Last-Event-ID"),
		HeartbeatGap: h.heartbeatGap,
		InitialFrame: appendFrame("pending", pending),
	}); err != nil {
		// Subscribe failed before the SSE upgrade (notably ErrEventLogExpired on a
		// stale Last-Event-ID). The response is still pristine, so emit a JSON 410.
		if sse.IsEventLogExpired(err) {
			httperr.Respond(c, httperr.New(http.StatusGone, "event_log_expired", "event log expired; fetch the run via GET /runs/:rid"))
			return
		}
		httperr.Respond(c, httperr.ErrInternal)
	}
}

// pendingEvent is the data payload of the pending SSE event.
type pendingEvent struct {
	RunID string `json:"run_id"`
}

// appendFrame builds one SSE frame for a named event with a JSON data payload.
func appendFrame(name string, data []byte) []byte {
	return []byte("event: " + name + "\ndata: " + string(data) + "\n\n")
}
