// Package handler implements the gateway external API handlers for the Agent
// run subdomain: POST /api/v1/agents/:id/runs/stream (SSE placeholder),
// POST /api/v1/agents/:id/runs/wait (poll placeholder), and
// GET /api/v1/agents/:id/runs/:run_id. Routes mount on the gateway /api/v1
// group behind the credentials.Authenticator middleware (Bearer/HMAC); the
// middleware already enforces agent_mismatch (:id vs token) and agent_disabled
// (status==published), so the handler reads the resolved agent_id from context
// and proceeds to write the runs row.
//
// v0.1 placeholder: stream emits pending → timeout; wait polls runs.status
// every 1s up to the timeout. Real SSE forwarding + Worker execution arrive in
// Phase 6 (add-gateway-sse-and-sandbox / add-worker-with-eino); the URL,
// status codes, error codes, and response shapes are stable across the swap.
package handler

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// DefaultStreamTimeout is the v0.1 placeholder SSE hold before emitting the
// timeout event (spec: 30s). Overridable in tests via HandlerConfig.
const DefaultStreamTimeout = 30 * time.Second

// DefaultWaitTimeout is the v0.1 placeholder poll deadline (spec: 5 minutes).
// Phase 6 replaces polling with Redis Pub/Sub so this becomes a true ceiling.
const DefaultWaitTimeout = 5 * time.Minute

// waitPollInterval is the runs.status poll cadence (spec: 1s, 300 polls max).
const waitPollInterval = 1 * time.Second

// Handler serves the /api/v1/agents/:id/runs/* external API routes. The
// Authenticator middleware runs before these handlers and sets the agent_id /
// auth_method in context; the handler creates the run row and returns the
// placeholder stream/wait/get behavior.
type Handler struct {
	creator *run.Creator
	store   run.Store
	// streamTimeout / waitTimeout are injectable so tests do not wait 30s/5m.
	streamTimeout time.Duration
	waitTimeout   time.Duration
	// pollInterval is the runs.status poll cadence (default 1s); injectable
	// for tests so they do not wait 1s between polls.
	pollInterval time.Duration
	logger       *slog.Logger
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// StreamTimeout defaults to DefaultStreamTimeout (30s).
	StreamTimeout time.Duration
	// WaitTimeout defaults to DefaultWaitTimeout (5m).
	WaitTimeout time.Duration
	// PollInterval defaults to waitPollInterval (1s).
	PollInterval time.Duration
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// NewHandler builds an external-API Handler. store is the run.Store (pg.RunStore);
// creator wraps it to resolve run_id/thread_id/JSONB. The Authenticator
// middleware is passed to Register (the handler does not own it).
func NewHandler(store run.Store, creator *run.Creator, cfg HandlerConfig) *Handler {
	h := &Handler{
		creator:       creator,
		store:         store,
		streamTimeout: cfg.StreamTimeout,
		waitTimeout:   cfg.WaitTimeout,
		pollInterval:  cfg.PollInterval,
		logger:        cfg.Logger,
	}
	if h.streamTimeout == 0 {
		h.streamTimeout = DefaultStreamTimeout
	}
	if h.waitTimeout == 0 {
		h.waitTimeout = DefaultWaitTimeout
	}
	if h.pollInterval == 0 {
		h.pollInterval = waitPollInterval
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

// Register mounts the external run routes onto g behind the Authenticator
// middleware. The /api/v1 group + agents/:id/runs path matches ARCHITECTURE §2;
// the :id param is what the Authenticator reads for its agent_mismatch check.
// The rate-limit middleware slot is intentionally empty (v0.1 passthrough);
// add-rate-limit-quota (Phase 8) will insert rateLimit.Middleware() here.
func (h *Handler) Register(g *gin.RouterGroup, auth gin.HandlerFunc) {
	v1 := g.Group("/api/v1")
	runs := v1.Group("/agents/:id/runs")
	runs.Use(auth)
	runs.POST("/stream", h.RunStream)
	runs.POST("/wait", h.RunWait)
	runs.GET("/:run_id", h.GetRun)
}

// --- helpers -------------------------------------------------------------

// agentID reads the credential-resolved agent id from context (set by the
// Authenticator middleware via credentials.CtxAgentID).
func agentID(c *gin.Context) string {
	v, _ := c.Get(credentials.CtxAgentID)
	id, _ := v.(string)
	return id
}

// authMethod reads the credential auth method ("bearer" | "hmac") from context.
func authMethod(c *gin.Context) string {
	v, _ := c.Get(credentials.CtxAuthMethod)
	m, _ := v.(string)
	return m
}

// respond writes a JSON success body. Mirrors the credentials handler helper.
func respond(c *gin.Context, status int, body any) {
	c.JSON(status, body)
}

// runRequest is the body for POST .../runs/stream and .../runs/wait.
type runRequest struct {
	Input    []run.Message `json:"input"`
	ThreadID string        `json:"thread_id"`
}

// validateRunRequest binds + validates the run request body. Returns false
// (after responding) on error.
func validateRunRequest(c *gin.Context) (runRequest, bool) {
	var req runRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return req, false
	}
	if len(req.Input) == 0 {
		httperr.Respond(c, run.ErrEmptyInput)
		return req, false
	}
	for _, m := range req.Input {
		if m.Role == "" {
			httperr.Respond(c, run.ErrEmptyInput.WithDetail("reason", "each message must have a non-empty role"))
			return req, false
		}
	}
	if req.ThreadID != "" && !validThreadID(req.ThreadID) {
		httperr.Respond(c, run.ErrInvalidThreadID)
		return req, false
	}
	return req, true
}

// validThreadID checks the 1-128 char length + no control characters rule
// (spec: invalid_thread_id on > 128 or control chars).
func validThreadID(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
