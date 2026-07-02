package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/gateway/sse"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// sandboxThreadRandomBytes is the CSPRNG length for the auto-generated sandbox
// thread_id suffix (sandbox-{agent}-{user}-{base62}). 8 bytes → ~11 base62 chars.
const sandboxThreadRandomBytes = 8

// RegisterSandbox mounts the Web-sandbox SSE endpoint onto the admin JWT group.
// Routes mount behind rbac.RequireAgentRole(admin,write); the handler resolves
// :name → agent_id itself (the middleware does not expose it) and bypasses the
// published-state check (draft/disabled agents are sandbox-testable). Soft-deleted
// agents still 404 (ResolveAgent returns ErrNotFound for tombstoned rows).
func (h *Handler) RegisterSandbox(g *gin.RouterGroup, r *rbac.RBAC) {
	agents := g.Group("/api/agents/:name")
	agents.POST("/sandbox/runs/stream", r.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.SandboxRunStream)
}

// SandboxRunStream handles POST /api/agents/:name/sandbox/runs/stream. It is the
// Web-sandbox entry point: JWT auth, a sandbox-prefixed thread_id, metadata
// marking the run as sandbox (so the Worker skips the published check), and SSE
// forwarding identical to the external stream endpoint. Unlike the external
// endpoint it does NOT require the agent to be published.
func (h *Handler) SandboxRunStream(c *gin.Context) {
	agentID, ok := h.resolveSandboxAgent(c)
	if !ok {
		return
	}

	var req runRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if len(req.Input) == 0 {
		httperr.Respond(c, run.ErrEmptyInput)
		return
	}
	for _, m := range req.Input {
		if m.Role == "" {
			httperr.Respond(c, run.ErrEmptyInput.WithDetail("reason", "each message must have a non-empty role"))
			return
		}
	}

	threadID, ok := h.resolveSandboxThreadID(c, agentID, req.ThreadID)
	if !ok {
		return
	}

	res, err := h.creator.CreateRun(c.Request.Context(), run.CreateRunInput{
		AgentID:        agentID,
		ThreadID:       threadID,
		Input:          req.Input,
		Source:         run.SourceSandbox,
		ClientIP:       c.ClientIP(),
		ClientUA:       c.Request.UserAgent(),
		Sandbox:        true,
		OperatorUserID: userIDFromContext(c),
	})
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
		if sse.IsEventLogExpired(err) {
			httperr.Respond(c, httperr.New(http.StatusGone, "event_log_expired", "event log expired; fetch the run via GET /runs/:rid"))
			return
		}
		httperr.Respond(c, httperr.ErrInternal)
	}
}

// resolveSandboxAgent maps :name → agent_id. Soft-deleted agents resolve to
// ErrNotFound → 404 agent_not_found (the sandbox must not reach a tombstoned
// agent). Name ambiguity (no team context) → 400.
func (h *Handler) resolveSandboxAgent(c *gin.Context) (string, bool) {
	name := c.Param("name")
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), rbac.ResolveAgentParams{Name: name})
	if err != nil {
		switch {
		case errors.Is(err, rbac.ErrNotFound):
			httperr.Respond(c, agent.ErrAgentNotFound)
		case errors.Is(err, rbac.ErrAmbiguous):
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "agent_name_ambiguous", "agent name matches multiple agents; specify a team"))
		default:
			httperr.Respond(c, err)
		}
		return "", false
	}
	return res.AgentID, true
}

// resolveSandboxThreadID enforces the sandbox- prefix on a caller-supplied
// thread_id, or generates one when none was supplied. A supplied thread_id
// without the prefix is 400 sandbox_thread_id_invalid (never silently fix it —
// the prefix is the isolation boundary between sandbox and production threads).
func (h *Handler) resolveSandboxThreadID(c *gin.Context, agentID, supplied string) (string, bool) {
	if supplied != "" {
		if !strings.HasPrefix(supplied, run.SandboxThreadPrefix) {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "sandbox_thread_id_invalid",
				"sandbox thread_id must start with "+run.SandboxThreadPrefix))
			return "", false
		}
		if !validThreadID(supplied) {
			httperr.Respond(c, run.ErrInvalidThreadID)
			return "", false
		}
		return supplied, true
	}
	body, err := crypto.RandomBase62(sandboxThreadRandomBytes)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return "", false
	}
	return run.SandboxThreadPrefix + agentID + "-" + userIDFromContext(c) + "-" + body, true
}

// userIDFromContext reads the JWT user id set by the admin JWT middleware.
// Redeclared locally (rbac redeclares the same key) so this package need not
// import httpserver/middleware on the gateway path.
func userIDFromContext(c *gin.Context) string {
	v, _ := c.Get("user_id")
	s, _ := v.(string)
	return s
}
