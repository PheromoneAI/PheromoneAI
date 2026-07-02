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

	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// DefaultStreamTimeout is no longer used to hold the SSE connection (Phase 6
// forwards real events until end); kept as the historical contract value for
// callers that referenced it. The wait endpoint ceiling is DefaultWaitTimeout.
const DefaultStreamTimeout = 30 * time.Second

// DefaultWaitTimeout is the wait endpoint ceiling (spec: 5 minutes). The wait
// loop now wakes on the Subscriber's end event instead of polling, so this is a
// true upper bound rather than a poll cadence.
const DefaultWaitTimeout = 5 * time.Minute

// DefaultHeartbeatGap is the SSE keep-alive cadence (spec: 15s).
const DefaultHeartbeatGap = 15 * time.Second

// DefaultCallbackWaitTimeout is the callback wait=true poll ceiling (spec: 60s).
// The callback wait path polls (v0.1); unlike RunWait it does not wake on the
// Subscriber's end event, so this bounds the poll loop.
const DefaultCallbackWaitTimeout = 60 * time.Second

// Handler serves the /api/v1/agents/:id/runs/* external API routes. The
// Authenticator middleware runs before these handlers and sets the agent_id /
// auth_method in context; the handler creates the run row and forwards the
// Worker's execution events over SSE (stream) or returns once the run ends
// (wait). subscriber bridges to the Redis Stream the Worker publishes to.
type Handler struct {
	creator    *run.Creator
	store      run.Store
	subscriber streambridge.Subscriber
	// cancelStore writes the interrupted status + ownership check for the cancel
	// endpoints (run.CancelStore; RunStore implements both Store and CancelStore).
	cancelStore run.CancelStore
	// publisher XADDs the cancel signal to run:{rid}:cancel so the Worker's
	// watchCancel goroutine (XREAD) picks it up. The gateway/admin are otherwise
	// subscribers; this Publisher is used solely for PublishCancel.
	publisher streambridge.Publisher
	// cancelMetrics records cancel_received_total{source}; nil until the cmd
	// main injects it via SetCancelMetrics (the registry is owned by the server,
	// which is constructed after the handler).
	cancelMetrics *cancelMetrics
	// rbacStore resolves agent :name → id for the sandbox/join/cancel endpoints
	// (admin JWT domain) and backs the join/cancel inline RBAC check. nil on the
	// gateway (external routes use :id from the Authenticator, never :name).
	rbacStore    rbac.Store
	waitTimeout  time.Duration
	heartbeatGap time.Duration
	// callbackStore writes the inject run + backs the dedup lookups for the
	// async-MCP-callback endpoint (run.CallbackStore; RunStore implements it).
	// nil when the handler does not serve callbacks (the gateway main always
	// wires the RunStore).
	callbackStore run.CallbackStore
	// refTokenSigner verifies the callback ref_token. The callback endpoint is
	// not behind the Authenticator (external MCP servers hold no AK/SK); the
	// ref_token is the sole credential. nil disables the callback route.
	refTokenSigner *callback.RefTokenSigner
	// callbackMetrics records the 4 callback Prometheus instruments; nil until
	// the cmd main injects it via SetCallbackRegistry (the registry is owned by
	// the server, constructed after the handler).
	callbackMetrics *callbackMetrics
	// callbackWaitTimeout bounds the wait=true poll (default 60s).
	callbackWaitTimeout time.Duration
	logger              *slog.Logger
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// Subscriber forwards run events to SSE. Required for stream/wait to forward
	// real events; when nil the handler still creates runs but stream/wait cannot
	// serve live events (gateway main always wires one).
	Subscriber streambridge.Subscriber
	// CancelStore writes the interrupted status + ownership check for the cancel
	// endpoints. Required for cancel to function; nil disables cancel (the
	// gateway/admin mains always wire the RunStore, which implements CancelStore).
	CancelStore run.CancelStore
	// Publisher XADDs the cancel signal to the cancel Stream. Required for the
	// cancel endpoints; the gateway/admin mains wire a streambridge Publisher
	// (used solely for PublishCancel).
	Publisher streambridge.Publisher
	// RBACStore resolves agent :name for the sandbox endpoint + backs the join
	// / cancel inline RBAC check (admin only). nil on the gateway.
	RBACStore rbac.Store
	// CallbackStore writes the inject run + backs the dedup lookups for the
	// async-MCP-callback endpoint. Required for the callback route to function;
	// nil disables callback (the gateway main wires the RunStore, which
	// implements CallbackStore).
	CallbackStore run.CallbackStore
	// RefTokenSigner verifies the callback ref_token. Required for the callback
	// route; the gateway main builds one from the shared JWT secret/iss/aud.
	RefTokenSigner *callback.RefTokenSigner
	// CallbackWaitTimeout defaults to DefaultCallbackWaitTimeout (60s).
	CallbackWaitTimeout time.Duration
	// WaitTimeout defaults to DefaultWaitTimeout (5m).
	WaitTimeout time.Duration
	// HeartbeatGap defaults to DefaultHeartbeatGap (15s).
	HeartbeatGap time.Duration
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// NewHandler builds an external-API Handler. store is the run.Store (pg.RunStore);
// creator wraps it to resolve run_id/thread_id/JSONB. The Authenticator
// middleware is passed to Register (the handler does not own it).
func NewHandler(store run.Store, creator *run.Creator, cfg HandlerConfig) *Handler {
	h := &Handler{
		creator:             creator,
		store:               store,
		subscriber:          cfg.Subscriber,
		cancelStore:         cfg.CancelStore,
		publisher:           cfg.Publisher,
		rbacStore:           cfg.RBACStore,
		callbackStore:       cfg.CallbackStore,
		refTokenSigner:      cfg.RefTokenSigner,
		callbackWaitTimeout: cfg.CallbackWaitTimeout,
		waitTimeout:         cfg.WaitTimeout,
		heartbeatGap:        cfg.HeartbeatGap,
		logger:              cfg.Logger,
	}
	if h.waitTimeout == 0 {
		h.waitTimeout = DefaultWaitTimeout
	}
	if h.heartbeatGap == 0 {
		h.heartbeatGap = DefaultHeartbeatGap
	}
	if h.callbackWaitTimeout == 0 {
		h.callbackWaitTimeout = DefaultCallbackWaitTimeout
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

// Register mounts the external run routes onto g behind the Authenticator
// middleware. The /api/v1 group + agents/:id/runs path matches ARCHITECTURE §2;
// the :id param is what the Authenticator reads for its agent_mismatch check.
// quotaMW is the rate-limit QuotaMiddleware (nil = passthrough, for tests / a
// gateway that has not wired rate-limiting). When non-nil it runs AFTER the
// Authenticator (agent_id is resolved + caller ctx keys are set first).
func (h *Handler) Register(g *gin.RouterGroup, auth gin.HandlerFunc, quotaMW gin.HandlerFunc) {
	v1 := g.Group("/api/v1")
	runs := v1.Group("/agents/:id/runs")
	runs.Use(auth)
	if quotaMW != nil {
		runs.Use(quotaMW)
	}
	runs.POST("/stream", h.RunStream)
	runs.POST("/wait", h.RunWait)
	runs.GET("/:run_id", h.GetRun)
	runs.POST("/:run_id/cancel", h.CancelExternal)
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

// quotaFields reads the QuotaMiddleware's pre-allocation context values (set
// only when the route passed through QuotaMiddleware with a committed token
// pre-allocation) and projects them into the run.Creator input. Returns zero
// values when the middleware did not set them (sandbox/join, or fail-open).
func quotaFields(c *gin.Context) (tokenPre *int64, window, caller string, warn []string) {
	if v, ok := c.Get(ratelimit.CtxTokenPreallocated); ok {
		if n, _ := v.(int64); ok {
			tokenPre = &n
		}
	}
	if v, ok := c.Get(ratelimit.CtxQuotaWindow); ok {
		window, _ = v.(string)
	}
	if v, ok := c.Get(ratelimit.CtxQuotaCaller); ok {
		caller, _ = v.(string)
	}
	if v, ok := c.Get(ratelimit.CtxQuotaWarnDimensions); ok {
		warn, _ = v.([]string)
	}
	return tokenPre, window, caller, warn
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
