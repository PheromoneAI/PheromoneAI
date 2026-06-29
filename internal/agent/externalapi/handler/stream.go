package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// sseHeaders is the set of headers required for a spec-compliant SSE response
// (Content-Type, no-cache, keep-alive, and X-Accel-Buffering to bypass nginx
// buffering). Applied once before the first event.
func sseHeaders(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
}

// sseEvent writes one SSE event: "event: <name>\ndata: <json>\n\n". The data
// payload is JSON-encoded. Flush pushes it to the client immediately.
func sseEvent(c *gin.Context, name string, data any) {
	payload, err := json.Marshal(data)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", name, payload)
	c.Writer.Flush()
}

// RunStream handles POST /api/v1/agents/:id/runs/stream. It writes the pending
// run row, upgrades to SSE, emits a pending event, then holds the connection
// for streamTimeout before emitting timeout (v0.1 placeholder: Phase 6
// add-gateway-sse-and-sandbox replaces the hold with a Redis Stream subscribe
// that forwards real token/thinking/tool_call events). On client disconnect
// (ctx done) the handler returns immediately; the pending run row is retained
// so the worker can still execute it and the client can poll GET /runs/:rid.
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
	})
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	sseHeaders(c)
	sseEvent(c, "pending", pendingEvent{RunID: res.RunID})

	// Hold until the placeholder timeout or client disconnect. Phase 6 replaces
	// this select with a Redis Stream subscriber loop forwarding run events.
	timer := time.NewTimer(h.streamTimeout)
	defer timer.Stop()
	select {
	case <-c.Request.Context().Done():
		return
	case <-timer.C:
		sseEvent(c, "timeout", timeoutEvent{Message: "worker_not_implemented"})
	}
}

// pendingEvent is the data payload of the pending SSE event.
type pendingEvent struct {
	RunID string `json:"run_id"`
}

// timeoutEvent is the data payload of the v0.1 placeholder timeout SSE event.
type timeoutEvent struct {
	Message string `json:"message"`
}
