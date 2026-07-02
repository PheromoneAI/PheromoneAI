// Package handler implements the admin HTTP handlers for the evaluation
// subdomain: scenario CRUD, template library, eval run start/list/detail/cancel,
// SSE progress, export/report, share links, and comparison. Routes mount on the
// JWT-protected admin group (RequireAgentRole for /api/agents/:name/eval/* and
// JWT-only for /api/eval/templates); the public share endpoint /share/eval/:token
// mounts on a separate no-JWT group.
//
// Per ARCHITECTURE §2 (落点偏差校正): the proposal's "internal/gateway/handler"
// target does not exist — eval handlers live in internal/eval/handler, following
// the project's internal/{domain}/handler convention (same as team/agent/plugin
// handlers). The SSE progress endpoint subscribes the eval:{rid}:progress
// Pub/Sub channel (NOT streambridge — eval progress is fire-and-forget, see
// eval.ProgressPublisher).
package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Handler serves all /api/agents/:name/eval/* + /api/eval/templates routes on
// the admin JWT group, plus the public /share/eval/:token route.
type Handler struct {
	store     eval.Store
	rbac      *rbac.RBAC
	rbacStore rbac.Store
	rdb       *redisstore.Client
	cache     *eval.ComparisonCache
	launcher  RunLauncher
}

// HandlerConfig carries the optional eval handler dependencies.
type HandlerConfig struct {
	ComparisonCache *eval.ComparisonCache
	Launcher        RunLauncher
}

// NewHandler builds an eval Handler. rdb is used by the SSE progress endpoint to
// SUBSCRIBE eval:{rid}:progress; nil disables live progress (terminal-only).
func NewHandler(store eval.Store, r *rbac.RBAC, rbacStore rbac.Store, rdb *redisstore.Client, cfg HandlerConfig) *Handler {
	cache := cfg.ComparisonCache
	if cache == nil {
		cache = eval.NewComparisonCache(eval.ComparisonDefaultCacheTTL)
	}
	return &Handler{store: store, rbac: r, rbacStore: rbacStore, rdb: rdb, cache: cache, launcher: cfg.Launcher}
}

// Register mounts the eval routes on the JWT-protected admin group.
func (h *Handler) Register(g *gin.RouterGroup) {
	evalGroup := g.Group("/api/agents/:name/eval")
	read := h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead)
	write := h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite)
	admin := h.rbac.RequireAgentRole(rbac.AgentRoleAdmin)

	scenarios := evalGroup.Group("/scenarios")
	scenarios.GET("", read, h.listScenarios)
	scenarios.POST("", write, h.createScenario)
	scenarios.GET("/:sid", read, h.getScenario)
	scenarios.PUT("/:sid", write, h.updateScenario)
	scenarios.DELETE("/:sid", write, h.deleteScenario)
	scenarios.POST("/:sid/duplicate", write, h.duplicateScenario)
	scenarios.POST("/:sid/runs", write, h.startEvalRun)

	runs := evalGroup.Group("/runs")
	runs.GET("", read, h.listEvalRuns)
	runs.GET("/:rid", read, h.getEvalRun)
	runs.POST("/:rid/cancel", write, h.cancelEvalRun)
	runs.GET("/:rid/events", read, h.evalRunEvents)
	runs.GET("/:rid/export", read, h.exportEvalRun)
	runs.GET("/:rid/report", read, h.reportEvalRun)
	runs.POST("/:rid/share", admin, h.createShareLink)

	evalGroup.POST("/compare", read, h.compareEvalRuns)
	evalGroup.GET("/compare/:cid", read, h.getComparison)

	templates := g.Group("/api/eval/templates")
	templates.GET("", h.listTemplates)
	templates.POST("", h.createTemplate)
	templates.POST("/:tid/use", write, h.useTemplate)
}

// RegisterShare mounts the public /share/eval/:token route on a NO-JWT group.
func (h *Handler) RegisterShare(g *gin.RouterGroup) {
	g.GET("/share/eval/:token", h.getShareLink)
}

// resolveAgentID resolves the URL :name to an agent_id via rbac. The rbac
// middleware does not expose agent_id, so the handler re-resolves (same pattern
// as the agent handler). Returns false on a rendered error.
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

// respond renders a JSON body; httperr.Respond handles errors.
func respond(c *gin.Context, status int, body any) { c.JSON(status, body) }

// evalErrToHTTP maps an eval sentinel error to an *httperr.Error with the right
// status + code. Non-sentinel errors pass through (httperr.Respond renders them
// as 500 internal_error). This keeps eval error codes (scenario_not_found,
// eval_run_not_found, share_token_invalid, ...) surfacing correctly.
func evalErrToHTTP(err error) error {
	switch {
	case errors.Is(err, eval.ErrScenarioNotFound):
		return httperr.New(http.StatusNotFound, "scenario_not_found", "scenario not found")
	case errors.Is(err, eval.ErrEvalRunNotFound):
		return httperr.New(http.StatusNotFound, "eval_run_not_found", "eval run not found")
	case errors.Is(err, eval.ErrTemplateNotFound):
		return httperr.New(http.StatusNotFound, "template_not_found", "template not found")
	case errors.Is(err, eval.ErrShareTokenInvalid):
		return httperr.New(http.StatusUnauthorized, "share_token_invalid", "share token is invalid")
	case errors.Is(err, eval.ErrShareTokenExpired):
		return httperr.New(http.StatusGone, "share_token_expired", "share link has expired")
	case errors.Is(err, eval.ErrSharePasswordReqd):
		return httperr.New(http.StatusUnauthorized, "share_password_required", "a valid X-Share-Password header is required")
	}
	return err
}
