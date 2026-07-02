package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// cancelMetrics holds the cancel-path Prometheus instruments. The gateway and
// admin each register one against their server's private registry (so two
// servers in one test process do not collide). A nil *cancelMetrics is safe —
// every method is a no-op — so a Handler built without metrics (unit tests)
// still compiles and runs.
type cancelMetrics struct {
	received *prometheus.CounterVec // cancel_received_total{source}
	registry *prometheus.Registry
}

// newCancelMetrics builds and registers the cancel instruments on reg. reg may
// be nil (noop, used in unit tests that do not spin up a registry).
func newCancelMetrics(reg *prometheus.Registry) *cancelMetrics {
	m := &cancelMetrics{
		received: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cancel_received_total",
			Help: "Run cancel requests received, by source (web/api).",
		}, []string{"source"}),
		registry: reg,
	}
	if reg != nil {
		reg.MustRegister(m.received)
	}
	return m
}

// incReceived records a cancel request from the given source ("web" / "api").
func (m *cancelMetrics) incReceived(source string) {
	if m == nil || m.registry == nil {
		return
	}
	m.received.WithLabelValues(source).Inc()
}

// cancelRequest is the body for POST .../runs/:run_id/cancel. action is optional
// (defaults to interrupt).
type cancelRequest struct {
	Action string `json:"action"`
}

// cancelResponse is the 202 body. Idempotent is true when the run was already
// 'interrupted' (a prior cancel already moved it) — the call is still a success.
type cancelResponse struct {
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	Idempotent bool   `json:"idempotent"`
}

// CancelExternal handles POST /api/v1/agents/:id/runs/:run_id/cancel. The
// Authenticator middleware has already verified the credential matches :id, so
// the handler reads the resolved agent_id from context and confirms the run
// belongs to that agent (token A cannot cancel token B's run) before cancelling.
// source="api" for the external metric label.
func (h *Handler) CancelExternal(c *gin.Context) {
	agentID := agentID(c)
	runID := c.Param("run_id")
	h.handleCancel(c, runID, agentID, "api", true)
}

// CancelInternal handles POST /api/threads/:tid/runs/:rid/cancel (admin JWT
// domain). The run's agent is resolved from the run (not the URL) and access is
// enforced inline (read-or-above) — same shape as the join endpoint. source="web".
func (h *Handler) CancelInternal(c *gin.Context) {
	runID := c.Param("rid")
	agentID, err := h.store.GetRunAgentID(c.Request.Context(), runID)
	if err != nil {
		if errors.Is(err, run.ErrRunNotFound) {
			httperr.Respond(c, run.ErrRunNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	if !h.authorizeRunRead(c, agentID) {
		httperr.Respond(c, rbac.ErrAgentRoleDenied)
		return
	}
	h.handleCancel(c, runID, agentID, "web", false)
}

// handleCancel is the shared cancel body for both endpoints. checkOwner governs
// whether the run's agent ownership is re-verified against agentID (the external
// endpoint does, since :id is the Authenticator-resolved agent; the internal
// endpoint already resolved agentID from the run and does not need to re-check).
func (h *Handler) handleCancel(c *gin.Context, runID, agentID, source string, checkOwner bool) {
	var req cancelRequest
	// Body is optional (action defaults to interrupt). Decode manually so an
	// empty body (io.EOF) leaves req zero-valued rather than erroring; only a
	// non-empty, malformed body is a 400 invalid_body.
	if c.Request.Body != nil {
		dec := json.NewDecoder(c.Request.Body)
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
			return
		}
	}
	if !run.IsValidCancelAction(req.Action) {
		httperr.Respond(c, run.ErrInvalidCancelAction)
		return
	}
	action := req.Action
	if action == "" {
		action = run.ActionInterrupt
	}

	ctx := c.Request.Context()
	if checkOwner {
		if err := h.cancelStore.CheckRunOwner(ctx, runID, agentID); err != nil {
			if errors.Is(err, run.ErrRunNotFound) {
				httperr.Respond(c, run.ErrRunNotFound)
				return
			}
			httperr.Respond(c, err)
			return
		}
	}

	idempotent, err := h.cancelRun(ctx, runID, action)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	h.cancelMetrics.incReceived(source)
	respond(c, http.StatusAccepted, cancelResponse{RunID: runID, Status: run.StatusInterrupted, Idempotent: idempotent})
}

// cancelRun is the shared cancel helper (admin + gateway). It marks the run
// 'interrupted' (recording abort_action), then XADDs the cancel signal to the
// run's cancel Stream so the Worker's watchCancel goroutine picks it up.
//
// Returns (idempotent, nil) on success. idempotent=true means the run was
// already 'interrupted' (a prior cancel already moved it) — the call still
// succeeds and does NOT re-XADD (the Stream already carries the signal).
// Returns a non-nil *httperr.Error (409 run_already_terminated / 404
// run_not_found / 500) on failure.
func (h *Handler) cancelRun(ctx context.Context, runID, action string) (bool, error) {
	if _, err := h.cancelStore.MarkRunInterrupted(ctx, runID, action); err != nil {
		if !errors.Is(err, run.ErrRunNotFound) {
			return false, err
		}
		// 0-row mark: the run was already interrupted or terminal, or missing.
		// Disambiguate by reading the bare status.
		status, sErr := h.cancelStore.GetRunStatusByID(ctx, runID)
		if sErr != nil {
			if errors.Is(sErr, run.ErrRunNotFound) {
				return false, run.ErrRunNotFound
			}
			return false, sErr
		}
		if status == run.StatusInterrupted {
			// Already interrupted by a prior cancel — idempotent success, do
			// NOT re-XADD (the cancel Stream already carries the signal).
			return true, nil
		}
		if run.IsTerminalForCancel(status) {
			return false, run.ErrRunAlreadyTerminated
		}
		// pending/running but the mark returned 0 rows — a concurrent
		// transition raced; treat as terminated to be safe (fail closed).
		return false, run.ErrRunAlreadyTerminated
	}

	// Mark hit: publish the cancel signal to the cancel Stream so the Worker's
	// watchCancel (XREAD) delivers it. PublishCancel is best-effort — if Redis
	// is down the heartbeat fallback channel still cancels the run within 5s.
	if err := h.publisher.PublishCancel(ctx, runID); err != nil {
		h.logger.Warn("cancel_publish_failed", "run_id", runID, "error", err)
	}
	return false, nil
}

// SetCancelRegistry registers the cancel metrics on the server's registry and
// wires them into the handler. Called from the cmd main's mount closure, where
// the server (and its registry) is available. Before this call the handler is
// noop on metrics. reg may be nil (metrics stay noop).
func (h *Handler) SetCancelRegistry(reg *prometheus.Registry) {
	h.cancelMetrics = newCancelMetrics(reg)
}

// RegisterCancel mounts the internal cancel endpoint onto the admin JWT group.
// The route lives at /api/threads/:tid/runs/:rid/cancel; the handler resolves
// run_id → agent_id and enforces read-or-above RBAC inline (the agent is not in
// the URL, so RequireAgentRole cannot be used — same shape as join).
func (h *Handler) RegisterCancel(g *gin.RouterGroup) {
	g.POST("/api/threads/:tid/runs/:rid/cancel", h.CancelInternal)
}
