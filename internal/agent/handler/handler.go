// Package handler implements the admin HTTP handlers for the Agent platform
// subdomain: Agent CRUD, the lifecycle endpoints (publish/disable/archive/
// restore), duplicate, and import/export. Routes mount on the JWT-protected
// group; sub-groups are guarded by rbac (RequireTeamRole for team-scoped
// create/list/import, RequireAgentRole for agent-scoped read/write/admin).
//
// Per ARCHITECTURE §2 the agent CRUD/lifecycle/duplicate/export endpoints use
// the single-segment :name path (/api/agents/:name/...); only the capability
// links (skills/mcp-servers/tool-groups) use the team/name two-segment form,
// and those live in internal/plugin/handler. The team-list shell
// (GET /api/teams/:tid/agents) is owned here and replaces the
// add-team-management placeholder.
package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// agentIDRandomBytes is the byte length fed to crypto.RandomBase62 for the
// `agent-<base62>` id (design: agent-{nanoid(8)} style). 6 bytes → ~8 base62
// chars, low collision risk; the handler retries once on a PK clash.
const agentIDRandomBytes = 6

// Invalidator drops the plugin loader cache for an agent. The agent handler
// calls it after a PATCH changes tool_groups (spec: Plugin Loader 缓存失效
// hook). Defined here (the consumer) so this package does not import
// internal/plugin; the loader satisfies it structurally.
type Invalidator interface {
	Invalidate(agentID string)
}

// ToolGroupLister returns the names of all registered tool groups. The agent
// handler validates PATCH tool_groups against it (spec: tool_group_unknown).
// Defined here (the consumer) so this package does not import internal/plugin;
// a thin adapter wraps plugin.ListGroups in cmd/admin.
type ToolGroupLister interface {
	ListGroupNames() []string
}

// CardRebuilder rebuilds + persists an Agent's A2A Agent Card. Defined here
// (the consumer) so this package does not import internal/a2a; a thin adapter
// wraps a2a.MaybeRebuildAgentCard + CardEndpointStore.UpdateAgentCard in
// cmd/admin. nil → no card rebuild (admin pre-A2A, or tests).
type CardRebuilder interface {
	// RebuildCard rebuilds the card for agentID and persists it. It must NOT
	// block the caller on failure (spec: 失败不阻塞主流程) — log a WARN and
	// keep the old card. The handler calls it after publish / PATCH of card-
	// bearing fields / PUT skills.
	RebuildCard(ctx context.Context, agentID string)
}

// Handler serves all /api/agents and /api/teams/:tid/agents routes. rbac guards
// the sub-groups (shared cache); rbacStore resolves agent name→id (the rbac
// middleware resolves internally and does not expose agent_id). invalidator is
// nil-safe (admin has no loader); rdb publishes cross-process invalidation.
// creds is the first-publish hook (noop until add-agent-credentials lands).
// groups validates PATCH tool_groups (nil → skip validation).
type Handler struct {
	store       agent.Store
	rbac        *rbac.RBAC
	rbacStore   rbac.Store // resolves agent name→id (middleware does not expose it)
	invalidator Invalidator
	groups      ToolGroupLister
	rdb         *redisstore.Client
	creds       agent.CredentialsHook
	cardRebuild CardRebuilder          // nil → no A2A card rebuild (admin pre-A2A / tests)
	idGen       func() (string, error) // overridable in tests
	logger      *slog.Logger
	// adminRuns backs the LogsTab run history (add-web-agent-detail-tabs).
	// nil → listRuns/getRun return 503 (admin wires the real store; tests may omit).
	adminRuns run.AdminRunStore
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// IDGen generates the random suffix of a new agent_id. Defaults to
	// crypto.RandomBase62(agentIDRandomBytes). Tests inject a deterministic gen.
	IDGen func() (string, error)
	// Groups validates PATCH tool_groups; nil skips the check (admin wires the
	// real lister; tests may omit it).
	Groups ToolGroupLister
	// CardRebuilder rebuilds + persists the A2A Agent Card after publish / PATCH
	// of card-bearing fields. nil → no rebuild.
	CardRebuilder CardRebuilder
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// NewHandler builds an Agent handler. store is the pg.AgentStore; rbac is the
// shared RBAC instance; rbacStore resolves agent name→id; invalidator is the
// plugin loader (nil on admin is fine — admin has no loader, worker owns it,
// and the PATCH tool_groups path still publishes cross-process invalidation);
// rdb publishes cross-process invalidation; creds is the first-publish hook
// (nil → NoopCredentialsHook); cfg.CardRebuilder rebuilds the A2A card (nil →
// no rebuild).
func NewHandler(store agent.Store, r *rbac.RBAC, rbacStore rbac.Store, invalidator Invalidator, rdb *redisstore.Client, creds agent.CredentialsHook, cfg HandlerConfig) *Handler {
	h := &Handler{
		store: store, rbac: r, rbacStore: rbacStore,
		invalidator: invalidator, groups: cfg.Groups, rdb: rdb,
		creds: creds, cardRebuild: cfg.CardRebuilder, idGen: cfg.IDGen, logger: cfg.Logger,
	}
	if h.idGen == nil {
		h.idGen = defaultAgentIDGen
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	if h.creds == nil {
		h.creds = agent.NoopCredentialsHook
	}
	return h
}

// SetAdminRunStore wires the run history store for the LogsTab (add-web-agent-
// detail-tabs). Mount-time injection (same pattern as SetCallbackRegistry) so
// NewHandler's signature stays stable for existing callers. nil → listRuns/
// getRun return 503.
func (h *Handler) SetAdminRunStore(s run.AdminRunStore) { h.adminRuns = s }

// Register mounts every agent route onto the JWT-protected group g.
func (h *Handler) Register(g *gin.RouterGroup) {
	// Team-scoped create / list / import — guarded by team membership.
	teams := g.Group("/api/teams")
	teams.POST("/:tid/agents", h.rbac.RequireTeamRole(rbac.TeamRoleOwner, rbac.TeamRoleAdmin, rbac.TeamRoleMember), h.createAgent)
	teams.GET("/:tid/agents", h.rbac.RequireTeamRole(rbac.TeamRoleOwner, rbac.TeamRoleAdmin, rbac.TeamRoleMember), h.listAgents)
	teams.POST("/:tid/agents/import", h.rbac.RequireTeamRole(rbac.TeamRoleOwner, rbac.TeamRoleAdmin, rbac.TeamRoleMember), h.importAgent)

	// Platform public catalog — any authenticated user (no team membership).
	g.GET("/api/agents/public", h.listPublicAgents)

	// Agent-scoped CRUD / lifecycle / duplicate / export — guarded by agent
	// role. :name resolves within the team context when :tid is present; for
	// the single-segment /api/agents/:name form the rbac middleware resolves
	// by name (cross-team ambiguous → 400).
	agents := g.Group("/api/agents/:name")
	agents.GET("", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.getAgent)
	agents.PATCH("", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.updateAgent)
	agents.DELETE("", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.deleteAgent)
	agents.POST("/publish", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.publishAgent)
	agents.POST("/disable", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.disableAgent)
	agents.POST("/archive", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.archiveAgent)
	agents.POST("/restore", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.restoreAgent)
	agents.POST("/duplicate", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.duplicateAgent)
	agents.GET("/export", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.exportAgent)
	// Run history (LogsTab) — read+ guarded, scoped by the resolved agent_id.
	agents.GET("/runs", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.listRuns)
	agents.GET("/runs/:rid", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.getRun)
}

// --- helpers --------------------------------------------------------------

func (h *Handler) userID(c *gin.Context) string { return middleware.ParseUserID(c) }
func (h *Handler) name(c *gin.Context) string   { return c.Param("name") }
func (h *Handler) tid(c *gin.Context) string    { return c.Param("tid") }

// resolveAgentID resolves the :name (scoped to :tid when present) to an
// agent_id via the rbac store. The rbac middleware already did this internally
// to enforce the role; we redo it here because the middleware does not expose
// agent_id (same pattern as internal/plugin/handler).
func (h *Handler) resolveAgentID(c *gin.Context) (string, bool) {
	p := rbac.ResolveAgentParams{Name: h.name(c)}
	if tid := h.tid(c); tid != "" {
		p.TeamID = tid
	}
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), p)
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

// invalidate drops the loader cache for an agent and publishes the
// cross-process invalidation. Both are nil-safe (admin has no loader; tests
// may have no redis). Mirrors internal/plugin/handler.invalidate.
func (h *Handler) invalidate(agentID string) {
	if h.invalidator != nil {
		h.invalidator.Invalidate(agentID)
	}
	if h.rdb != nil {
		if err := h.rdb.Publish(context.Background(), invalidationChannel(agentID), "").Err(); err != nil {
			h.logger.Warn("agent capability invalidation publish failed", "agent_id", agentID, "error", err)
		}
	}
}

// invalidationChannel is the Redis Pub/Sub channel name for an agent's cache
// invalidation (same scheme as internal/plugin/handler so the worker
// subscriber picks it up).
func invalidationChannel(agentID string) string {
	return "agent:" + agentID + ":invalidate"
}

// parsePage reads page/page_size query params with sane bounds (same defaults
// as the team handler so the contract is uniform).
func parsePage(c *gin.Context) (page, pageSize, offset int) {
	page = atoiDefault(c.Query("page"), 1)
	pageSize = atoiDefault(c.Query("page_size"), 20)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	offset = (page - 1) * pageSize
	return
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// respond renders a JSON body; httperr.Respond is used for errors elsewhere.
func respond(c *gin.Context, status int, body any) { c.JSON(status, body) }

// toAgentResponse maps a domain AgentRow to the API response. Time fields are
// RFC3339 strings (the frontend parses them uniformly).
func toAgentResponse(a agent.AgentRow) agent.AgentResponse {
	groups := a.ToolGroups
	if groups == nil {
		groups = []string{}
	}
	return agent.AgentResponse{
		AgentID:                a.AgentID,
		Name:                   a.Name,
		Description:            a.Description,
		Soul:                   a.Soul,
		Avatar:                 a.Avatar,
		ModelName:              a.ModelName,
		ToolGroups:             groups,
		ToolGroupsAll:          a.ToolGroupsAll,
		ThinkingEnabled:        a.ThinkingEnabled,
		ReasoningEffort:        a.ReasoningEffort,
		Status:                 a.Status,
		TeamID:                 a.TeamID,
		TeamName:               a.TeamName,
		Visibility:             a.Visibility,
		SubagentEnabled:        a.SubagentEnabled,
		MaxConcurrentSubagents: int(a.MaxConcurrentSubagents),
		ExtraConfig:            a.ExtraConfig,
		CreatedBy:              a.CreatedBy,
		CreatedAt:              a.CreatedAt.UTC().Format(timeRFC3339),
		UpdatedAt:              a.UpdatedAt.UTC().Format(timeRFC3339),
	}
}

// toPublicAgentResponse maps a domain row to the trimmed public catalog view.
func toPublicAgentResponse(a agent.AgentRow) agent.PublicAgentResponse {
	return agent.PublicAgentResponse{
		AgentID:     a.AgentID,
		Name:        a.Name,
		TeamID:      a.TeamID,
		TeamName:    a.TeamName,
		Description: a.Description,
		Avatar:      a.Avatar,
		UpdatedAt:   a.UpdatedAt.UTC().Format(timeRFC3339),
	}
}
