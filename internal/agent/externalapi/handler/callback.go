package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/agentmesh/agentmesh/internal/agent/callback"
	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// callbackWaitPollInterval is the wait=true poll cadence (spec: 200ms). The
// v0.1 callback wait polls; a later proposal may wake on the Subscriber's end
// event (same evolution as RunWait).
const callbackWaitPollInterval = 200 * time.Millisecond

// callbackMetrics holds the 4 async-MCP-callback Prometheus instruments. The
// gateway registers one against its server's private registry (so two servers
// in one test process do not collide). A nil *callbackMetrics is safe — every
// method is a no-op — so a Handler built without metrics (unit tests) still
// compiles and runs.
type callbackMetrics struct {
	received      *prometheus.CounterVec // callback_received_total{mcp_server,tool_name,outcome}
	invalid       *prometheus.CounterVec // callback_invalid_total{reason}
	duplicate     *prometheus.CounterVec // callback_duplicate_total{mcp_server}
	injectLatency prometheus.ObserverVec // inject_run_latency_seconds{mcp_server}
	registry      *prometheus.Registry
}

// newCallbackMetrics builds and registers the callback instruments on reg. reg
// may be nil (noop, used in unit tests that do not spin up a registry).
func newCallbackMetrics(reg *prometheus.Registry) *callbackMetrics {
	m := &callbackMetrics{
		received: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "callback_received_total",
			Help: "Async MCP callbacks received, by mcp_server/tool_name/outcome (outcome=accepted|already_processed).",
		}, []string{"mcp_server", "tool_name", "outcome"}),
		invalid: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "callback_invalid_total",
			Help: "Async MCP callbacks rejected at ref_token verification, by reason (token_invalid|token_expired|mismatch).",
		}, []string{"reason"}),
		duplicate: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "callback_duplicate_total",
			Help: "Async MCP callbacks rejected as duplicate (inflight), by mcp_server.",
		}, []string{"mcp_server"}),
		injectLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "inject_run_latency_seconds",
			Help:    "Latency from callback arrival to inject run insertion (the Worker has not yet claimed it).",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"mcp_server"}),
		registry: reg,
	}
	if reg != nil {
		reg.MustRegister(m.received, m.invalid, m.duplicate, m.injectLatency)
	}
	return m
}

func (m *callbackMetrics) incReceived(mcpServer, toolName, outcome string) {
	if m == nil || m.registry == nil {
		return
	}
	m.received.WithLabelValues(mcpServer, toolName, outcome).Inc()
}

func (m *callbackMetrics) incInvalid(reason string) {
	if m == nil || m.registry == nil {
		return
	}
	m.invalid.WithLabelValues(reason).Inc()
}

func (m *callbackMetrics) incDuplicate(mcpServer string) {
	if m == nil || m.registry == nil {
		return
	}
	m.duplicate.WithLabelValues(mcpServer).Inc()
}

func (m *callbackMetrics) observeInjectLatency(mcpServer string, d time.Duration) {
	if m == nil || m.registry == nil {
		return
	}
	m.injectLatency.WithLabelValues(mcpServer).Observe(d.Seconds())
}

// callbackResponse is the 202 body (wait=false) and the 200 body (wait=true hit
// terminal). inject_run_id is set on 202 / 200-wait; status="already_processed"
// on the idempotent 200 (a prior callback already drove a successful run).
type callbackResponse struct {
	InjectRunID string          `json:"inject_run_id,omitempty"`
	Status      string          `json:"status,omitempty"`
	Output      json.RawMessage `json:"output,omitempty"`
}

// HandleMCPCallback handles POST /api/v1/callbacks/mcp/:thread_id/:run_id. The
// route is NOT behind the Authenticator (external MCP servers hold no AK/SK);
// the ref_token is the sole credential. Mirrors the cancel.go flow shape:
// verify ref_token → dedup → resolve original run → build external_event →
// insert inject run → (wait?) → respond.
func (h *Handler) HandleMCPCallback(c *gin.Context) {
	if h.refTokenSigner == nil || h.callbackStore == nil || h.creator == nil {
		// The gateway main always wires all three; reaching here is a misconfig.
		httperr.Respond(c, httperr.ErrInternal)
		return
	}

	// 1-2. Verify ref_token + path-consistency.
	claims, ok := h.verifyCallback(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()

	// 3-4. Dedup (inflight → 409; already-processed → 200).
	if h.dedupCallback(ctx, c, claims) {
		return
	}

	// 5. Resolve the original run's agent (assistant_id). Not found → 404
	// callback_target_thread_not_found (the run — and thus its thread — does
	// not exist).
	agentID, err := h.store.GetRunAgentID(ctx, claims.RunID)
	if err != nil {
		if errors.Is(err, run.ErrRunNotFound) {
			httperr.Respond(c, run.ErrCallbackTargetThreadNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}

	// 6-8. Build the external_event payload + insert the inject run.
	inject, err := h.insertInjectRun(ctx, c, claims, agentID)
	if err != nil {
		if errors.Is(err, run.ErrCallbackAlreadyInflight) {
			h.callbackMetrics.incDuplicate(claims.MCPServer)
			httperr.Respond(c, run.ErrCallbackAlreadyInflight)
			return
		}
		httperr.Respond(c, err)
		return
	}
	h.callbackMetrics.incReceived(claims.MCPServer, claims.ToolName, "accepted")

	// 9. wait=true → poll until terminal (success/failed/cancelled) or 60s. The
	// inject run is NOT cancelled on timeout — the Worker keeps processing it.
	if c.Query("wait") == "true" {
		status, waitErr := h.waitForInjectRun(ctx, inject.RunID)
		if waitErr != nil {
			httperr.Respond(c, waitErr)
			return
		}
		respond(c, http.StatusOK, callbackResponse{
			InjectRunID: inject.RunID,
			Status:      status.Status,
			Output:      callbackJSONRaw(status.Output),
		})
		return
	}

	// 10. Default (wait=false): 202 + inject_run_id.
	respond(c, http.StatusAccepted, callbackResponse{InjectRunID: inject.RunID})
}

// verifyCallback parses + validates the ref_token and checks path-consistency
// (claims.ThreadID/RunID must match the URL). On any failure it responds and
// returns ok=false; the caller returns immediately.
func (h *Handler) verifyCallback(c *gin.Context) (*callback.RefClaims, bool) {
	refToken := c.Query("ref_token")
	claims, err := h.refTokenSigner.Parse(refToken)
	if err != nil {
		if errors.Is(err, callback.ErrRefTokenExpired) {
			h.callbackMetrics.incInvalid("token_expired")
			httperr.Respond(c, run.ErrRefTokenExpired)
			return nil, false
		}
		h.callbackMetrics.incInvalid("token_invalid")
		httperr.Respond(c, run.ErrRefTokenInvalid)
		return nil, false
	}
	if claims.ThreadID != c.Param("thread_id") || claims.RunID != c.Param("run_id") {
		h.callbackMetrics.incInvalid("mismatch")
		httperr.Respond(c, run.ErrRefTokenMismatch)
		return nil, false
	}
	return claims, true
}

// dedupCallback runs the two dedup checks. Returns true if the request was
// handled (inflight → 409, already-processed → 200) and the caller should
// return; false means proceed to insert. A non-ErrRunNotFound store error is
// responded as 500 and returns true.
func (h *Handler) dedupCallback(ctx context.Context, c *gin.Context, claims *callback.RefClaims) bool {
	inflightStatuses := []string{run.StatusPending, run.StatusRunning}
	if _, err := h.callbackStore.FindRunByToolCallID(ctx, claims.ThreadID, claims.ToolCallID, inflightStatuses); err == nil {
		h.callbackMetrics.incDuplicate(claims.MCPServer)
		httperr.Respond(c, run.ErrCallbackAlreadyInflight)
		return true
	} else if !errors.Is(err, run.ErrRunNotFound) {
		httperr.Respond(c, err)
		return true
	}
	if _, err := h.callbackStore.FindRunByToolCallID(ctx, claims.ThreadID, claims.ToolCallID, []string{run.StatusSuccess}); err == nil {
		h.callbackMetrics.incReceived(claims.MCPServer, claims.ToolName, "already_processed")
		respond(c, http.StatusOK, callbackResponse{Status: "already_processed"})
		return true
	} else if !errors.Is(err, run.ErrRunNotFound) {
		httperr.Respond(c, err)
		return true
	}
	return false
}

// insertInjectRun reads the callback body, builds the external_event SystemMessage
// + metadata JSONB, and inserts the priority=10 inject run. The caller maps
// ErrCallbackAlreadyInflight (a concurrent unique-index violation) to 409.
func (h *Handler) insertInjectRun(ctx context.Context, c *gin.Context, claims *callback.RefClaims, agentID string) (run.RunResult, error) {
	// Read the callback body (the MCP server's async result JSON). Empty body is
	// allowed (fire-and-forget) → null inside the external_event tag.
	resultJSON, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return run.RunResult{}, httperr.New(http.StatusBadRequest, "invalid_body", "request body could not be read")
	}
	msg := callback.BuildExternalEventMessage(claims.ToolCallID, claims.ToolName, claims.MCPServer, resultJSON)
	inputJSON, err := json.Marshal([]run.Message{msg})
	if err != nil {
		return run.RunResult{}, httperr.ErrInternal
	}
	metadataJSON, err := json.Marshal(map[string]any{
		"source":          "external_event",
		"tool_call_id":    claims.ToolCallID,
		"mcp_server":      claims.MCPServer,
		"tool_name":       claims.ToolName,
		"callback_run_id": claims.RunID,
	})
	if err != nil {
		return run.RunResult{}, httperr.ErrInternal
	}
	start := time.Now()
	defer func() { h.callbackMetrics.observeInjectLatency(claims.MCPServer, time.Since(start)) }()
	return h.creator.CreateInjectRun(ctx, run.InjectRunInput{
		ThreadID:     claims.ThreadID,
		AgentID:      agentID,
		InputJSON:    inputJSON,
		MetadataJSON: metadataJSON,
		Priority:     10,
	})
}

// waitForInjectRun polls the inject run's status every callbackWaitPollInterval
// until it reaches a terminal state (success/failed/cancelled) or the
// callbackWaitTimeout elapses. Timeout → ErrCallbackWaitTimeout (504); the run
// is left intact. A vanished run mid-poll → ErrRunNotFound.
func (h *Handler) waitForInjectRun(ctx context.Context, injectRunID string) (run.InjectRunStatus, error) {
	deadline := time.Now().Add(h.callbackWaitTimeout)
	ticker := time.NewTicker(callbackWaitPollInterval)
	defer ticker.Stop()
	for {
		status, err := h.callbackStore.GetInjectRunStatus(ctx, injectRunID)
		if err != nil {
			return run.InjectRunStatus{}, err
		}
		if run.IsTerminal(status.Status) {
			return status, nil
		}
		if time.Now().After(deadline) {
			return run.InjectRunStatus{}, run.ErrCallbackWaitTimeout
		}
		select {
		case <-ctx.Done():
			return run.InjectRunStatus{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// SetCallbackRegistry registers the callback metrics on the server's registry
// and wires them into the handler. Called from the cmd main's mount closure,
// where the server (and its registry) is available. Before this call the
// handler is noop on callback metrics. reg may be nil (metrics stay noop).
func (h *Handler) SetCallbackRegistry(reg *prometheus.Registry) {
	h.callbackMetrics = newCallbackMetrics(reg)
}

// RegisterCallback mounts the async-MCP-callback route onto g. The route is NOT
// behind the Authenticator (external MCP servers hold no AK/SK; the ref_token
// is the sole credential). The rate-limit middleware slot is intentionally
// empty (v0.1 passthrough); add-rate-limit-quota (Phase 8) inserts
// rateLimit.Middleware() here.
func (h *Handler) RegisterCallback(g *gin.RouterGroup) {
	cb := g.Group("/api/v1/callbacks/mcp")
	// TODO(add-rate-limit-quota): cb.Use(rateLimit.Middleware()) — per-IP /
	// per-ref_token rate limiting to prevent abuse / probing.
	cb.POST("/:thread_id/:run_id", h.HandleMCPCallback)
}

// callbackJSONRaw returns b as a json.RawMessage, or nil when b is empty (SQL
// NULL), so the wait response's Output field omits from JSON when absent.
func callbackJSONRaw(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}
