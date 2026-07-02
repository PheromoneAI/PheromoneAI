// Package handler implements the admin HTTP handlers for the Team subdomain:
// Team CRUD, member management, the onboarding endpoint, the agent-list shell,
// and the platform-admin cross-team view. Routes are mounted by cmd/admin onto
// the JWT-protected group; sub-groups are guarded with rbac.RequireTeamRole /
// rbac.RequirePlatformAdmin (ARCHITECTURE §2 admin route table).
package handler

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/team"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// teamIDRandomBytes is the byte length fed to crypto.RandomBase62 for the
// `team-<base62>` id. 6 bytes → ~8 base62 chars (~2.8e14 combinations), low
// enough collision risk to retry on the rare PK clash.
const teamIDRandomBytes = 6

// TeamIDPrefix matches the `agent-` style: human-friendly, URL-safe ids.
const TeamIDPrefix = "team-"

// Handler serves all /api/teams, /api/onboarding, and /api/admin/teams routes.
// A single instance is constructed at admin startup and shared across route
// groups; the rbac instance is held so member mutations can invalidate its
// cache immediately (design: RBAC 缓存失效时机).
type Handler struct {
	store      team.Store
	rbac       *rbac.RBAC
	idGen      func() (string, error) // overridable in tests
	logger     *slog.Logger
	usageStore ratelimit.TeamUsageStore // optional: backs GET /api/teams/:tid/usage
	counter    *ratelimit.RedisCounter  // optional: fills rpm_current in usage
	nowFunc    func() time.Time         // overridable in tests (usage RPM key)
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// IDGen generates the random suffix of a new team_id. Defaults to
	// crypto.RandomBase62(teamIDRandomBytes). Tests inject a deterministic gen.
	IDGen func() (string, error)
	// Logger defaults to slog.Default(); tests inject a buffered logger.
	Logger *slog.Logger
	// UsageStore backs the team usage aggregation endpoint. When nil, the
	// /api/teams/:tid/usage route is not registered (the capability is opt-in
	// per process; admin wires it, tests may skip it).
	UsageStore ratelimit.TeamUsageStore
	// Counter fills each agent's rpm_current in the usage response from the
	// Redis RPM counter. When nil, rpm_current is reported as 0. May be nil even
	// when UsageStore is set (RPM is best-effort).
	Counter *ratelimit.RedisCounter
	// NowFunc defaults to time.Now; tests inject a fixed clock so the RPM key
	// (which is minute-scoped) is deterministic.
	NowFunc func() time.Time
}

// NewHandler builds a Team handler. store is the pg.TeamStore, rbac is the
// shared RBAC instance whose cache must be invalidated on membership changes.
func NewHandler(store team.Store, r *rbac.RBAC, cfg HandlerConfig) *Handler {
	h := &Handler{
		store:      store,
		rbac:       r,
		idGen:      cfg.IDGen,
		logger:     cfg.Logger,
		usageStore: cfg.UsageStore,
		counter:    cfg.Counter,
		nowFunc:    cfg.NowFunc,
	}
	if h.idGen == nil {
		h.idGen = defaultTeamIDGen
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	if h.nowFunc == nil {
		h.nowFunc = time.Now
	}
	return h
}

// Register mounts every team route onto the JWT-protected group g. Sub-groups
// carry the rbac guards; the leaf handlers run only after the guard passes.
func (h *Handler) Register(g *gin.RouterGroup) {
	// /api/onboarding — any authenticated user (no team membership needed).
	g.GET("/api/onboarding", h.onboarding)

	// /api/teams — CRUD. Create/list are user-scoped; detail/patch/delete are
	// guarded per-team via the :tid param.
	teams := g.Group("/api/teams")
	teams.POST("", h.createTeam)
	teams.GET("", h.listTeams)
	teams.GET("/:tid", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin, team.RoleMember), h.getTeam)
	teams.PATCH("/:tid", h.rbac.RequireTeamRole(team.RoleOwner), h.updateTeam)
	teams.DELETE("/:tid", h.rbac.RequireTeamRole(team.RoleOwner), h.deleteTeam)

	// /api/teams/:tid/usage — team-wide usage aggregation (member+). Opt-in:
	// registered only when a TeamUsageStore is wired (admin wires it; tests and
	// processes without the capability skip it).
	if h.usageStore != nil {
		teams.GET("/:tid/usage", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin, team.RoleMember), h.getTeamUsage)
	}

	// /api/teams/:tid/members — member management.
	members := teams.Group("/:tid/members", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin, team.RoleMember))
	members.GET("", h.listMembers)
	members.POST("", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin), h.addMember)
	members.PATCH("/:uid", h.rbac.RequireTeamRole(team.RoleOwner), h.updateMemberRole)
	members.DELETE("/:uid", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin), h.removeMember)

	// /api/teams/:tid/agents is owned by the agent handler
	// (add-agent-crud-lifecycle), which replaced this package's placeholder
	// shell with a real filtered query. The URL/middleware/error contract is
	// unchanged (spec delta: team-rbac Agent 列表壳端点).

	// /api/admin/teams — platform-admin cross-team view.
	admin := g.Group("/api/admin/teams", h.rbac.RequirePlatformAdmin())
	admin.GET("", h.adminListTeams)
	admin.POST("/:tid/owner", h.adminAppointOwner)
}

// --- helpers --------------------------------------------------------------

func (h *Handler) userID(c *gin.Context) string   { return middleware.ParseUserID(c) }
func (h *Handler) tid(c *gin.Context) string      { return c.Param("tid") }
func (h *Handler) uidParam(c *gin.Context) string { return c.Param("uid") }

// toTeamResponse maps a TeamRow to the API response. role defaults to the row's
// role, or the operator's resolved role when the row has none (admin view).
func toTeamResponse(t team.TeamRow, fallbackRole string) team.TeamResponse {
	role := t.Role
	if role == "" {
		role = fallbackRole
	}
	return team.TeamResponse{
		TeamID:      t.TeamID,
		Name:        t.Name,
		Description: t.Description,
		Avatar:      t.Avatar,
		MemberCount: t.MemberCount,
		AgentCount:  t.AgentCount,
		Role:        role,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// parsePage reads page/page_size query params with sane bounds.
func parsePage(c *gin.Context) (page, pageSize, offset int) {
	page = atoiDefault(c.Query("page"), 1)
	pageSize = atoiDefault(c.Query("page_size"), team.DefaultPageSize)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = team.DefaultPageSize
	}
	if pageSize > team.MaxPageSize {
		pageSize = team.MaxPageSize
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
func respond(c *gin.Context, status int, body any) {
	c.JSON(status, body)
}

// --- 3. Team CRUD ---------------------------------------------------------

func (h *Handler) createTeam(c *gin.Context) {
	var req team.CreateTeamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if err := team.ValidateName(req.Name); err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := team.ValidateAvatar(req.Avatar); err != nil {
		httperr.Respond(c, err)
		return
	}
	uid := h.userID(c)

	// Retry once on a PK collision — base62(6) collisions are astronomically
	// rare but not impossible, and a silent 500 would be a poor UX. A name
	// clash (ix_teams_name) surfaces as the same 23505, so re-check by name:
	// if the name already exists it's a 409, not a retryable id collision.
	var row team.TeamRow
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		id, idErr := h.idGen()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate team id"))
			return
		}
		teamID := TeamIDPrefix + id
		row, err = h.store.CreateTeamWithOwner(c.Request.Context(), team.CreateTeamParams{
			TeamID:      teamID,
			Name:        req.Name,
			Description: req.Description,
			Avatar:      req.Avatar,
			CreatedBy:   uid,
		})
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			// Distinguish a name clash (409) from a team_id PK collision (retry).
			if existing, lookupErr := h.store.GetTeamByName(c.Request.Context(), req.Name); lookupErr == nil && existing.TeamID != "" {
				httperr.Respond(c, team.ErrTeamNameTaken)
				return
			}
			continue
		}
		if isUniqueViolation(err) {
			httperr.Respond(c, team.ErrTeamNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, toTeamResponse(row, team.RoleOwner))
}

func (h *Handler) listTeams(c *gin.Context) {
	rows, err := h.store.ListTeamsByUser(c.Request.Context(), h.userID(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]team.TeamResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, toTeamResponse(r, ""))
	}
	respond(c, http.StatusOK, team.TeamListResponse{Items: items, Total: int64(len(items)), Page: 1, PageSize: len(items)})
}

func (h *Handler) getTeam(c *gin.Context) {
	tid := h.tid(c)
	row, err := h.store.GetTeam(c.Request.Context(), tid)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	// Detail shows the caller's own role; resolve it via the store so a platform
	// admin (who bypassed the rbac guard) still sees their membership role, or
	// "admin" when they are not a member.
	role := team.RoleAdmin
	if m, mErr := h.store.GetTeamMember(c.Request.Context(), tid, h.userID(c)); mErr == nil {
		role = m.Role
	}
	respond(c, http.StatusOK, toTeamResponse(row, role))
}

func (h *Handler) updateTeam(c *gin.Context) {
	var req team.UpdateTeamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	// Load current to apply a partial patch with sensible defaults.
	current, err := h.store.GetTeam(c.Request.Context(), h.tid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	name, description, avatar := current.Name, current.Description, current.Avatar
	if req.Name != nil {
		if vErr := team.ValidateName(*req.Name); vErr != nil {
			httperr.Respond(c, vErr)
			return
		}
		name = *req.Name
	}
	if req.Description != nil {
		description = *req.Description
	}
	if req.Avatar != nil {
		if vErr := team.ValidateAvatar(*req.Avatar); vErr != nil {
			httperr.Respond(c, vErr)
			return
		}
		avatar = *req.Avatar
	}
	row, err := h.store.UpdateTeam(c.Request.Context(), h.tid(c), name, description, avatar)
	if err != nil {
		// Mirror createTeam: a 23505 on ix_teams_name (partial unique index over
		// live teams) means the requested name is taken by another non-deleted
		// team → 409 team_name_taken, never the raw DB error. Renaming a team to
		// its own current name does NOT trip the index (PG allows a row to equal
		// itself), so that path falls through to the success branch below.
		if isUniqueViolation(err) {
			httperr.Respond(c, team.ErrTeamNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, toTeamResponse(row, team.RoleOwner))
}

func (h *Handler) deleteTeam(c *gin.Context) {
	tid := h.tid(c)
	agents, err := h.store.CountAgentsByTeam(c.Request.Context(), tid)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if agents > 0 {
		httperr.Respond(c, team.ErrTeamHasAgents.WithDetail("agent_count", agents))
		return
	}
	if err := h.store.SoftDelete(c.Request.Context(), tid); err != nil {
		httperr.Respond(c, err)
		return
	}
	// Drop cached roles for the team so any in-flight token's next request
	// re-checks membership against the now-tombstoned team.
	h.rbac.InvalidateTeam(tid, h.userID(c))
	c.Status(http.StatusNoContent)
}

// --- 4. Team members ------------------------------------------------------

func (h *Handler) listMembers(c *gin.Context) {
	rows, err := h.store.ListTeamMembers(c.Request.Context(), h.tid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]team.MemberResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, team.MemberResponse{
			UserID:      r.UserID,
			DisplayName: r.DisplayName,
			Avatar:      r.Avatar,
			Role:        r.Role,
			JoinedAt:    r.JoinedAt,
		})
	}
	respond(c, http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (h *Handler) addMember(c *gin.Context) {
	var req team.AddMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if !team.IsValidRole(req.Role) {
		httperr.Respond(c, team.ErrInvalidRole)
		return
	}
	// Only the platform-admin appoint endpoint may grant owner. A team
	// owner/admin adding a member with role=owner is rejected.
	if req.Role == team.RoleOwner {
		httperr.Respond(c, team.ErrCannotGrantOwner)
		return
	}
	tid := h.tid(c)
	exists, err := h.store.UserExists(c.Request.Context(), req.UserID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !exists {
		httperr.Respond(c, team.ErrTargetUserNotFound)
		return
	}
	if _, mErr := h.store.GetTeamMember(c.Request.Context(), tid, req.UserID); mErr == nil {
		httperr.Respond(c, team.ErrMemberExists)
		return
	}
	if err := h.store.AddTeamMember(c.Request.Context(), tid, req.UserID, req.Role); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.rbac.InvalidateTeam(tid, req.UserID)
	// Fetch back the joined row for a complete response.
	m, _ := h.store.GetTeamMember(c.Request.Context(), tid, req.UserID)
	respond(c, http.StatusCreated, team.MemberResponse{
		UserID:   req.UserID,
		Role:     req.Role,
		JoinedAt: m.JoinedAt,
	})
}

func (h *Handler) updateMemberRole(c *gin.Context) {
	var req team.UpdateMemberRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	if !team.IsValidRole(req.Role) {
		httperr.Respond(c, team.ErrInvalidRole)
		return
	}
	tid := h.tid(c)
	uid := h.uidParam(c)
	current, err := h.store.GetTeamMember(c.Request.Context(), tid, uid)
	if err != nil {
		// Not a member → treat as not found for the patch target.
		httperr.Respond(c, team.ErrTargetUserNotFound)
		return
	}
	// Last-owner protection: demoting the sole owner is rejected.
	if current.Role == team.RoleOwner && req.Role != team.RoleOwner {
		owners, oErr := h.store.CountTeamOwners(c.Request.Context(), tid)
		if oErr != nil {
			httperr.Respond(c, oErr)
			return
		}
		if owners <= 1 {
			httperr.Respond(c, team.ErrLastOwner)
			return
		}
	}
	if err := h.store.UpdateTeamMemberRole(c.Request.Context(), tid, uid, req.Role); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.rbac.InvalidateTeam(tid, uid)
	respond(c, http.StatusOK, gin.H{"user_id": uid, "role": req.Role})
}

func (h *Handler) removeMember(c *gin.Context) {
	tid := h.tid(c)
	uid := h.uidParam(c)
	current, err := h.store.GetTeamMember(c.Request.Context(), tid, uid)
	if err != nil {
		httperr.Respond(c, team.ErrTargetUserNotFound)
		return
	}
	// An admin (non-owner caller) cannot remove an owner. The rbac guard admits
	// owner+admin; distinguish via the caller's own membership.
	if current.Role == team.RoleOwner {
		caller, _ := h.store.GetTeamMember(c.Request.Context(), tid, h.userID(c))
		if caller.Role != team.RoleOwner {
			httperr.Respond(c, team.ErrCannotRemoveOwner)
			return
		}
		// Owner removing another owner (or self): last-owner protection.
		owners, oErr := h.store.CountTeamOwners(c.Request.Context(), tid)
		if oErr != nil {
			httperr.Respond(c, oErr)
			return
		}
		if owners <= 1 {
			httperr.Respond(c, team.ErrLastOwner)
			return
		}
	}
	if err := h.store.RemoveTeamMember(c.Request.Context(), tid, uid); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.rbac.InvalidateTeam(tid, uid)
	c.Status(http.StatusNoContent)
}

// --- 5. Agent list shell --------------------------------------------------
//
// The GET /api/teams/:tid/agents endpoint was a placeholder in this package
// and is now owned by internal/agent/handler (add-agent-crud-lifecycle). The
// real handler returns filtered, paginated AgentResponse items with the same
// URL/middleware/error contract.

// --- 6. Onboarding --------------------------------------------------------

func (h *Handler) onboarding(c *gin.Context) {
	count, err := h.store.CountTeamsByUser(c.Request.Context(), h.userID(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	suggestion := "ready"
	if count == 0 {
		suggestion = "create_team"
	}
	respond(c, http.StatusOK, team.OnboardingResponse{
		HasTeam:    count > 0,
		TeamCount:  count,
		Suggestion: suggestion,
	})
}

// --- 7. Platform admin ----------------------------------------------------

func (h *Handler) adminListTeams(c *gin.Context) {
	page, pageSize, offset := parsePage(c)
	includeDeleted := c.Query("include_deleted") == "true"
	var rows []team.TeamRow
	var total int64
	var err error
	if includeDeleted {
		rows, err = h.store.ListAllTeamsWithDeleted(c.Request.Context(), pageSize, offset)
		total, _ = h.store.CountAllTeamsWithDeleted(c.Request.Context())
	} else {
		rows, err = h.store.ListAllTeams(c.Request.Context(), pageSize, offset)
		total, _ = h.store.CountAllTeams(c.Request.Context())
	}
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]team.TeamResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, toTeamResponse(r, team.RoleAdmin))
	}
	respond(c, http.StatusOK, team.TeamListResponse{Items: items, Total: total, Page: page, PageSize: pageSize})
}

func (h *Handler) adminAppointOwner(c *gin.Context) {
	var req team.AppointOwnerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "request body is invalid"))
		return
	}
	tid := h.tid(c)
	// Confirm the team exists (active or tombstoned — admin can reassign either).
	if _, gErr := h.store.GetTeam(c.Request.Context(), tid); gErr != nil {
		httperr.Respond(c, gErr)
		return
	}
	exists, err := h.store.UserExists(c.Request.Context(), req.UserID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !exists {
		httperr.Respond(c, team.ErrTargetUserNotFound)
		return
	}
	if err := h.store.UpsertTeamOwner(c.Request.Context(), tid, req.UserID); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.rbac.InvalidateTeam(tid, req.UserID)
	h.logger.Warn("admin_appointed_owner",
		"team_id", tid,
		"target_user_id", req.UserID,
		"operator_user_id", h.userID(c),
	)
	respond(c, http.StatusOK, gin.H{"team_id": tid, "user_id": req.UserID, "role": team.RoleOwner})
}
