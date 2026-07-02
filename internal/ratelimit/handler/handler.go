// Package handler implements the admin quota management API (GET/PUT/DELETE
// /api/agents/:name/quota, GET .../usage, GET .../history). It mounts on the
// admin JWT group behind RequireAgentRole; read for GET, admin for PUT/DELETE.
package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Handler implements the quota management API.
type Handler struct {
	cache     *ratelimit.QuotaCache
	store     ratelimit.QuotaStore   // raw CRUD (bypasses cache for writes)
	history   ratelimit.HistoryStore // runs aggregation
	counter   *ratelimit.RedisCounter
	rbac      *rbac.RBAC
	rbacStore rbac.Store
}

// NewHandler builds a quota Handler. cache is the same *QuotaCache the gateway
// QuotaMiddleware uses, so PUT/DELETE can Invalidate it.
func NewHandler(cache *ratelimit.QuotaCache, store ratelimit.QuotaStore, history ratelimit.HistoryStore, counter *ratelimit.RedisCounter, r *rbac.RBAC, rbacStore rbac.Store) *Handler {
	return &Handler{cache: cache, store: store, history: history, counter: counter, rbac: r, rbacStore: rbacStore}
}

// Register mounts the quota routes on the JWT-protected admin group.
//
//	GET    /api/agents/:name/quota          — read (admin/write/read)
//	PUT    /api/agents/:name/quota          — admin
//	DELETE /api/agents/:name/quota          — admin
//	GET    /api/agents/:name/quota/usage    — read (admin/write/read)
//	GET    /api/agents/:name/quota/history  — read (admin/write/read)
func (h *Handler) Register(g *gin.RouterGroup) {
	grp := g.Group("/api/agents/:name/quota")
	read := h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead)
	admin := h.rbac.RequireAgentRole(rbac.AgentRoleAdmin)

	grp.GET("", read, h.getQuota)
	grp.PUT("", admin, h.putQuota)
	grp.DELETE("", admin, h.deleteQuota)
	grp.GET("/usage", read, h.getUsage)
	grp.GET("/history", read, h.getHistory)
}

// resolveAgentID resolves the URL :name to an agent_id via rbac (the rbac
// middleware does not expose agent_id, same pattern as eval/agent handlers).
// Returns false on a rendered error.
func (h *Handler) resolveAgentID(c *gin.Context) (string, bool) {
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), rbac.ResolveAgentParams{Name: c.Param("name")})
	if err != nil {
		switch {
		case errors.Is(err, rbac.ErrNotFound):
			httperr.Respond(c, httperr.New(http.StatusNotFound, "agent_not_found", "agent not found"))
		case errors.Is(err, rbac.ErrAmbiguous):
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "agent_name_ambiguous", "agent name matches multiple agents; specify a team"))
		default:
			httperr.Respond(c, err)
		}
		return "", false
	}
	return res.AgentID, true
}

func (h *Handler) userID(c *gin.Context) string { return middleware.ParseUserID(c) }

// quotaResponse is the GET /quota wire shape. Limits are 0 when unlimited.
type quotaResponse struct {
	AgentID            string `json:"agent_id"`
	Enabled            bool   `json:"enabled"`
	SoftLimit          bool   `json:"soft_limit"`
	TotalTokensLimit   int64  `json:"total_tokens_limit"`
	TotalTokensWindow  string `json:"total_tokens_window"`
	PerUserDailyLimit  int64  `json:"per_user_daily_limit"`
	PerUserHourlyLimit int64  `json:"per_user_hourly_limit"`
	RPMLimit           int64  `json:"rpm_limit"`
	UpdatedBy          string `json:"updated_by,omitempty"`
}

func toResponse(q ratelimit.QuotaConfig) quotaResponse {
	return quotaResponse{
		AgentID:            q.AgentID,
		Enabled:            q.Enabled,
		SoftLimit:          q.SoftLimit,
		TotalTokensLimit:   q.TotalTokensLimit,
		TotalTokensWindow:  string(q.TotalTokensWindow),
		PerUserDailyLimit:  q.PerUserDailyLimit,
		PerUserHourlyLimit: q.PerUserHourlyLimit,
		RPMLimit:           q.RPMLimit,
		UpdatedBy:          q.UpdatedBy,
	}
}

// getQuota returns the agent's quota config, or the default (enabled:false) when
// no row exists.
func (h *Handler) getQuota(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	cfg, err := h.store.Get(c.Request.Context(), agentID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, toResponse(cfg))
}

// putQuotaBody is the PUT /quota request. Limits ≤ 0 mean unlimited (NULL).
type putQuotaBody struct {
	Enabled            *bool   `json:"enabled"`
	SoftLimit          *bool   `json:"soft_limit"`
	TotalTokensLimit   *int64  `json:"total_tokens_limit"`
	TotalTokensWindow  *string `json:"total_tokens_window"`
	PerUserDailyLimit  *int64  `json:"per_user_daily_limit"`
	PerUserHourlyLimit *int64  `json:"per_user_hourly_limit"`
	RPMLimit           *int64  `json:"rpm_limit"`
}

// putQuota UPSERTs the quota config. updated_by = the operator user_id; the
// cache is invalidated so the middleware re-reads on the next request.
func (h *Handler) putQuota(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var body putQuotaBody
	if err := c.ShouldBindJSON(&body); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	window := ratelimit.WindowMonth
	if body.TotalTokensWindow != nil {
		w := ratelimit.Window(*body.TotalTokensWindow)
		if w != ratelimit.WindowDay && w != ratelimit.WindowWeek && w != ratelimit.WindowMonth {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_window", "total_tokens_window must be day/week/month"))
			return
		}
		window = w
	}
	cfg := ratelimit.QuotaConfig{
		AgentID:           agentID,
		Enabled:           true,
		TotalTokensWindow: window,
		UpdatedBy:         h.userID(c),
	}
	if body.Enabled != nil {
		cfg.Enabled = *body.Enabled
	}
	if body.SoftLimit != nil {
		cfg.SoftLimit = *body.SoftLimit
	}
	cfg.TotalTokensLimit = ptrInt64Val(body.TotalTokensLimit)
	cfg.PerUserDailyLimit = ptrInt64Val(body.PerUserDailyLimit)
	cfg.PerUserHourlyLimit = ptrInt64Val(body.PerUserHourlyLimit)
	cfg.RPMLimit = ptrInt64Val(body.RPMLimit)

	if err := h.store.Upsert(c.Request.Context(), cfg); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.cache.Invalidate(agentID)
	c.JSON(http.StatusOK, toResponse(cfg))
}

// deleteQuota removes the quota row (Agent returns to unlimited).
func (h *Handler) deleteQuota(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	if err := h.store.Delete(c.Request.Context(), agentID); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.cache.Invalidate(agentID)
	c.Status(http.StatusNoContent)
}

// usageResponse is the GET /quota/usage wire shape.
type usageResponse struct {
	AgentID    string                  `json:"agent_id"`
	Window     string                  `json:"window"`
	TokensUsed int64                   `json:"tokens_used"`
	RPMCurrent int64                   `json:"rpm_current"`
	TopCallers []ratelimit.CallerUsage `json:"top_callers"`
}

// getUsage reads the current Redis usage: token counter for the configured
// window, current-minute RPM, and top callers (today). Redis errors render 500
// (the operator retrying is the right move; fail-open is for the request path).
func (h *Handler) getUsage(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	cfg, err := h.store.Get(c.Request.Context(), agentID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	window := cfg.TotalTokensWindow
	if window == "" {
		window = ratelimit.WindowMonth
	}
	resp := usageResponse{AgentID: agentID, Window: string(window)}
	ctx := c.Request.Context()
	now := timeNowUTC()
	if h.counter != nil {
		if v, err := h.counter.TokensCurrent(ctx, agentID, window); err == nil {
			resp.TokensUsed = v
		}
		if v, err := h.counter.RPMCurrent(ctx, agentID, now); err == nil {
			resp.RPMCurrent = v
		}
		if callers, err := h.counter.TopCallers(ctx, agentID, now, 20); err == nil {
			resp.TopCallers = callers
		}
	}
	c.JSON(http.StatusOK, resp)
}

// historyResponse is the GET /quota/history wire shape.
type historyResponse struct {
	AgentID string                   `json:"agent_id"`
	Days    int                      `json:"days"`
	Points  []ratelimit.HistoryPoint `json:"points"`
}

// getHistory aggregates per-day requests + tokens from runs (excluding
// sandbox/eval). ?days defaults to 7, clamped to [1, 90].
func (h *Handler) getHistory(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	days := 7
	if s := c.Query("days"); s != "" {
		if d, err := strconv.Atoi(s); err == nil {
			days = d
		}
	}
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	points, err := h.history.QuotaHistory(c.Request.Context(), agentID, days)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, historyResponse{AgentID: agentID, Days: days, Points: points})
}

// ptrInt64Val dereferences a *int64, returning 0 for nil (unlimited).
func ptrInt64Val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// nowFunc is overridable in tests; production uses time.Now (UTC normalization
// happens inside the counter's key construction).
var nowFunc = func() time.Time { return time.Now() }

func timeNowUTC() time.Time { return nowFunc() }
