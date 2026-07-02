package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// --- POST /a2a/tasks/send --------------------------------------------------

// sendTaskRequest is the body for POST /a2a/tasks/send.
type sendTaskRequest struct {
	AgentID    string `json:"agent_id"`
	Message    string `json:"message"`
	SessionID  string `json:"session_id,omitempty"`
	WaitMode   bool   `json:"wait_mode"`
	WebhookURL string `json:"webhook_url,omitempty"`
}

// sendTaskResponse is the 200 body: the new task_id (= run_id), initial status,
// and the session_id (generated or reused).
type sendTaskResponse struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	SessionID string `json:"session_id"`
}

// SendTask handles POST /a2a/tasks/send. It validates the target agent is
// published + visible to the caller, resolves/generates the a2a session, inserts
// a pending run carrying the caller binding columns, and returns the task_id.
func (h *Handler) SendTask(c *gin.Context) {
	var req sendTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if req.AgentID == "" || req.Message == "" {
		respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "agent_id and message are required"))
		return
	}
	ctx := c.Request.Context()

	// Target visibility + published check (the card row carries visibility/
	// team/status + soft-delete marker).
	if ok := h.resolveA2ATarget(c, req.AgentID); !ok {
		return
	}

	// Session: reuse when the caller already owns one; else generate.
	callerAID := callerAgentID(c)
	sessionID, ok := h.resolveSession(c, req.SessionID, callerAID)
	if !ok {
		return
	}

	// metadata_json: a2a_task marker + optional webhook_url. runs.source is
	// 'a2a' (set in the CreateA2ARun SQL); the metadata distinguishes async
	// callbacks via source='a2a_callback' on the inject run.
	meta := map[string]any{"a2a_task": true}
	if req.WebhookURL != "" {
		meta["webhook_url"] = req.WebhookURL
	}
	metaJSON, _ := json.Marshal(meta)

	runID, err := h.creator.NewRunID()
	if err != nil {
		respondErr(c, err)
		return
	}
	task, err := h.runStore.CreateA2ARun(ctx, a2a.A2ATaskInput{
		RunID:         runID,
		ThreadID:      sessionID, // a2a_session_id IS thread_id
		TargetAgentID: req.AgentID,
		Input:         marshalInput(req.Message),
		MetadataJSON:  metaJSON,
		CallerAgentID: callerAID,
		CallerRunID:   c.GetHeader("X-A2A-Caller-Run-ID"),
		SessionID:     sessionID,
		WaitMode:      req.WaitMode,
	})
	if err != nil {
		respondErr(c, err)
		return
	}

	respond(c, http.StatusOK, sendTaskResponse{
		TaskID:    task.RunID,
		Status:    task.Status,
		SessionID: sessionID,
	})
}

// resolveA2ATarget loads the target agent's card row and enforces the published
// + visibility + soft-delete checks. Returns true on success (the caller
// proceeds); false when it already responded with an error.
func (h *Handler) resolveA2ATarget(c *gin.Context, agentID string) bool {
	ctx := c.Request.Context()
	target, err := h.cardStore.GetAgentForCard(ctx, agentID)
	if err != nil {
		respondErr(c, err)
		return false
	}
	if target.DeletedAt != nil {
		respondErr(c, a2a.ErrA2ATargetNotFound)
		return false
	}
	if target.Status != "published" {
		respondErr(c, a2a.ErrA2ATargetDisabled)
		return false
	}
	if !h.callerCanSeeAgent(c, target.Visibility, target.TeamID) {
		respondErr(c, a2a.ErrAgentNotVisible)
		return false
	}
	return true
}

// resolveSession resolves the a2a session id: reuse the supplied session when
// the caller owns it (same-caller-only), else generate a fresh one. Returns
// (sessionID, true) on success; (", false) when it already responded.
func (h *Handler) resolveSession(c *gin.Context, supplied, callerAID string) (string, bool) {
	if supplied == "" {
		sessionID, err := newSessionID()
		if err != nil {
			respondErr(c, err)
			return "", false
		}
		return sessionID, true
	}
	// Validate the caller owns this session (same-caller-only reuse). A user
	// JWT caller (no callerAID) cannot reuse a prior agent's session.
	if callerAID != "" {
		_, owned, sErr := h.runStore.FindA2ASession(c.Request.Context(), supplied, callerAID)
		if sErr != nil {
			respondErr(c, sErr)
			return "", false
		}
		if !owned {
			respondErr(c, a2a.ErrA2ASessionNotFound)
			return "", false
		}
	}
	return supplied, true
}

// --- POST /a2a/tasks/get ---------------------------------------------------

// getTaskRequest is the body for POST /a2a/tasks/get.
type getTaskRequest struct {
	TaskID string `json:"task_id"`
}

// GetTask handles POST /a2a/tasks/get. Returns the task's status + result/error.
// Scoped by the caller agent (Service Token / Bearer / HMAC). A user JWT caller
// is not a v0.1 hot path for tasks/get (a2a_call uses Service Token); it gets a
// 404 rather than a separate RBAC resolution path.
func (h *Handler) GetTask(c *gin.Context) {
	var req getTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if req.TaskID == "" {
		respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "task_id is required"))
		return
	}
	callerAID := callerAgentID(c)
	if callerAID == "" {
		// User JWT direct call — not supported for tasks/get in v0.1.
		respondErr(c, a2a.ErrA2ATargetNotFound)
		return
	}
	task, err := h.runStore.GetA2ATask(c.Request.Context(), req.TaskID, callerAID)
	if err != nil {
		respondErr(c, err)
		return
	}
	respond(c, http.StatusOK, taskResponse(task))
}

// taskResponse projects an a2a.A2ATask to the response body.
func taskResponse(t a2a.A2ATask) gin.H {
	out := gin.H{
		"task_id":  t.RunID,
		"status":   t.Status,
		"agent_id": t.AgentID,
	}
	if t.Status == "success" {
		out["result"] = json.RawMessage(t.Output)
	} else if t.ErrorMessage != "" {
		out["error"] = t.ErrorMessage
	}
	return out
}

// --- POST /a2a/tasks/cancel ------------------------------------------------

// cancelTaskRequest is the body for POST /a2a/tasks/cancel.
type cancelTaskRequest struct {
	TaskID string `json:"task_id"`
	Action string `json:"action"`
}

// CancelTask handles POST /a2a/tasks/cancel. Reuses the run cancel state
// machine (MarkRunInterrupted + PublishCancel) — the same logic as the external
// /api/v1/.../cancel endpoint, scoped by the caller agent.
func (h *Handler) CancelTask(c *gin.Context) {
	var req cancelTaskRequest
	// Body action is optional; decode manually so an empty body is OK.
	if c.Request.Body != nil {
		dec := json.NewDecoder(c.Request.Body)
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
			return
		}
	}
	if req.TaskID == "" {
		respondErr(c, httperr.New(http.StatusBadRequest, "invalid_body", "task_id is required"))
		return
	}
	if !run.IsValidCancelAction(req.Action) {
		respondErr(c, run.ErrInvalidCancelAction)
		return
	}
	action := req.Action
	if action == "" {
		action = run.ActionInterrupt
	}
	ctx := c.Request.Context()

	// Ownership: the caller agent must be the run's caller_agent_id. A wrong
	// caller gets 404 (no enumeration leak).
	if callerAID := callerAgentID(c); callerAID != "" {
		if _, err := h.runStore.GetA2ATask(ctx, req.TaskID, callerAID); err != nil {
			respondErr(c, err)
			return
		}
	}

	idempotent, err := h.cancelRun(ctx, req.TaskID, action)
	if err != nil {
		respondErr(c, err)
		return
	}
	respond(c, http.StatusAccepted, gin.H{
		"task_id":    req.TaskID,
		"status":     run.StatusInterrupted,
		"idempotent": idempotent,
	})
}

// cancelRun marks the run interrupted + publishes the cancel signal (mirrors
// externalapi/handler.cancelRun). Returns (idempotent, nil) on success. A 0-row
// mark disambiguates idempotent-interrupted (202, no re-XADD) vs terminal (409)
// vs missing (404) via GetRunStatusByID.
func (h *Handler) cancelRun(ctx context.Context, runID, action string) (bool, error) {
	if _, err := h.cancelStore.MarkRunInterrupted(ctx, runID, action); err != nil {
		if !errors.Is(err, run.ErrRunNotFound) {
			return false, err
		}
		status, sErr := h.cancelStore.GetRunStatusByID(ctx, runID)
		if sErr != nil {
			if errors.Is(sErr, run.ErrRunNotFound) {
				return false, run.ErrRunNotFound
			}
			return false, sErr
		}
		if status == run.StatusInterrupted {
			return true, nil
		}
		if run.IsTerminalForCancel(status) {
			return false, run.ErrRunAlreadyTerminated
		}
		return false, run.ErrRunAlreadyTerminated
	}
	if h.publisher != nil {
		// Best-effort: a publish failure is non-fatal (the heartbeat fallback
		// channel still cancels the run within 5s).
		_ = h.publisher.PublishCancel(ctx, runID)
	}
	return false, nil
}
