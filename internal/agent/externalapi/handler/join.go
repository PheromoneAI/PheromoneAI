package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/gateway/sse"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// RegisterJoin mounts the internal join SSE endpoint onto the admin JWT group.
// The route lives at /api/threads/:tid/runs/:rid/join; the handler resolves
// run_id → agent_id itself and runs the RBAC check inline (RequireAgentRole
// cannot, because the agent is not in the URL — it is looked up from the run).
func (h *Handler) RegisterJoin(g *gin.RouterGroup) {
	g.GET("/api/threads/:tid/runs/:rid/join", h.JoinRun)
}

// JoinRun handles GET /api/threads/:tid/runs/:rid/join. It is the Web frontend's
// reconnect / multi-device-sync entry: a user who can READ the agent joins an
// in-progress or recently-finished run's event stream, resuming from
// Last-Event-ID. An already-terminal run (Stream still in TTL) immediately
// replays its events including the end frame; a Stream past its TTL returns 410.
func (h *Handler) JoinRun(c *gin.Context) {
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

	if err := sse.ServeSSE(c, sse.StreamConfig{
		Subscriber:   h.subscriber,
		RunID:        runID,
		LastEventID:  c.GetHeader("Last-Event-ID"),
		HeartbeatGap: h.heartbeatGap,
		// No InitialFrame: join attaches to an existing run; the pending event
		// was for the originator and would be a duplicate on reconnect.
	}); err != nil {
		if sse.IsEventLogExpired(err) {
			httperr.Respond(c, httperr.New(http.StatusGone, "event_log_expired", "event log expired; fetch the run via GET /api/threads/:tid/runs/:rid"))
			return
		}
		httperr.Respond(c, httperr.ErrInternal)
	}
}

// authorizeRunRead enforces read-or-above access to the run's agent. It mirrors
// rbac.RequireAgentRole's decision tree (platform-admin → team owner → agent
// role) but resolves the agent from the run rather than the URL. Returns false
// (the caller emits agent_role_denied) on any denial or lookup error — fail
// closed, never leak whether the agent exists.
func (h *Handler) authorizeRunRead(c *gin.Context, agentID string) bool {
	if isPlatformAdminCtx(c) {
		return true
	}
	uid := userIDFromContext(c)
	ctx := c.Request.Context()

	team, err := h.rbacStore.GetAgentTeamID(ctx, agentID)
	if err != nil {
		return false
	}
	if owner, err := h.rbacStore.IsTeamOwner(ctx, team, uid); err == nil && owner {
		return true
	}
	role, err := h.rbacStore.GetAgentMemberRole(ctx, agentID, uid)
	if err != nil {
		return false
	}
	switch role {
	case rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead:
		return true
	default:
		return false
	}
}

// isPlatformAdminCtx reads the is_platform_admin flag set by the JWT middleware.
func isPlatformAdminCtx(c *gin.Context) bool {
	v, _ := c.Get("is_platform_admin")
	b, _ := v.(bool)
	return b
}
