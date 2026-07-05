package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// createAgent handles POST /api/teams/{tid}/agents. Creates the agent + an admin
// agent_members row for the creator in one transaction (spec: Agent 创建 Handler
// 事务). Defaults are applied for omitted fields; name is validated and the
// (team_id, name) uniqueness is enforced by the DB index.
func (h *Handler) createAgent(c *gin.Context) {
	var req agent.CreateAgentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, agent.ErrInvalidRequestBody)
		return
	}
	if err := agent.ValidateName(req.Name); err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := agent.ValidateAvatar(req.Avatar); err != nil {
		httperr.Respond(c, err)
		return
	}
	tid := h.tid(c)
	uid := h.userID(c)

	// Validate model_name exists in team models if provided
	if req.ModelName != "" {
		exists, err := h.store.TeamModelExists(c.Request.Context(), tid, req.ModelName)
		if err != nil {
			httperr.Respond(c, err)
			return
		}
		if !exists {
			httperr.Respond(c, agent.ErrModelNotAvailable.WithDetail("model_name", req.ModelName))
			return
		}
	}

	params := buildCreateParams(req, tid, uid)
	// Retry once on a PK collision (astronomically rare for base62(6)).
	var row agent.AgentRow
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		id, idErr := h.idGen()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate agent id"))
			return
		}
		params.AgentID = agent.AgentIDPrefix + id
		row, err = h.store.CreateAgentWithAdmin(c.Request.Context(), params)
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			// A name clash (not an id clash) surfaces here too; distinguish by
			// re-checking: if the name already exists in the team it is a 409,
			// not a retryable id collision. We let the second attempt re-fail
			// and then map below.
			if existing, lookupErr := h.store.GetAgentByTeamAndName(c.Request.Context(), tid, req.Name); lookupErr == nil && existing.AgentID != "" {
				httperr.Respond(c, agent.ErrAgentNameTaken)
				return
			}
			continue
		}
		if isUniqueViolation(err) {
			httperr.Respond(c, agent.ErrAgentNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, toAgentResponse(row))
}

// buildCreateParams applies the spec defaults to a create request and returns
// the store params (visibility=private, thinking_enabled=true, reasoning=medium,
// subagent_enabled=true, max_concurrent=3). tool_groups honors the tri-state:
// nil pointer → all (NULL), [] → none, [...] → subset.
func buildCreateParams(req agent.CreateAgentRequest, teamID, createdBy string) agent.CreateAgentParams {
	p := agent.CreateAgentParams{
		Name:                   req.Name,
		Description:            req.Description,
		Soul:                   req.Soul,
		Avatar:                 req.Avatar,
		ModelName:              req.ModelName,
		ThinkingEnabled:        agent.DefaultThinkingEnabled,
		ReasoningEffort:        agent.DefaultReasoningEffort,
		Status:                 agent.StatusDraft,
		TeamID:                 teamID,
		Visibility:             agent.DefaultVisibility,
		SubagentEnabled:        agent.DefaultSubagentEnabled,
		MaxConcurrentSubagents: int32(agent.DefaultMaxConcurrentSubagents),
		CreatedBy:              createdBy,
	}
	if req.Visibility != "" {
		p.Visibility = req.Visibility
	}
	if req.ReasoningEffort != "" {
		p.ReasoningEffort = req.ReasoningEffort
	}
	if req.ThinkingEnabled != nil {
		p.ThinkingEnabled = *req.ThinkingEnabled
	}
	if req.SubagentEnabled != nil {
		p.SubagentEnabled = *req.SubagentEnabled
	}
	if req.MaxConcurrentSubagents != nil {
		p.MaxConcurrentSubagents = clampMaxConcurrent(*req.MaxConcurrentSubagents)
	}
	if req.ToolGroups == nil {
		p.ToolGroupsAll = true // NULL → load all groups
	} else {
		p.ToolGroups = *req.ToolGroups
	}
	if req.ExtraConfig != nil {
		p.ExtraConfig = req.ExtraConfig
	}
	return p
}

// listAgents handles GET /api/teams/{tid}/agents. Replaces the
// add-team-management placeholder with a real filtered, paginated query (spec:
// Agent 列表过滤与分页 / 替换占位实现). URL/middleware/error contract is unchanged.
func (h *Handler) listAgents(c *gin.Context) {
	page, pageSize, offset := parsePage(c)
	rows, total, err := h.store.ListAgentsByTeam(c.Request.Context(), agent.ListFilter{
		TeamID:   h.tid(c),
		Status:   c.Query("status"),
		Q:        c.Query("q"),
		PageSize: pageSize,
		Offset:   offset,
	})
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]agent.AgentResponse, 0, len(rows))
	for _, r := range rows {
		resp := toAgentResponse(r)
		resp.CurrentUserRole = h.resolveCallerRole(c, r)
		items = append(items, resp)
	}
	respond(c, http.StatusOK, agent.AgentListResponse{Items: items, Total: total, Page: page, PageSize: pageSize})
}

// listPublicAgents handles GET /api/agents/public. Returns the platform catalog
// of published+public agents (optionally one team). JWT-only (no team
// membership); no SOUL/model/extra_config to avoid leaking configuration.
func (h *Handler) listPublicAgents(c *gin.Context) {
	page, pageSize, offset := parsePage(c)
	_ = page
	rows, err := h.store.ListPublicAgents(c.Request.Context(), c.Query("team_id"), pageSize, offset)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]agent.PublicAgentResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, toPublicAgentResponse(r))
	}
	respond(c, http.StatusOK, agent.PublicAgentListResponse{Items: items})
}

// getAgent handles GET /api/agents/{name}. Returns the full AgentResponse.
func (h *Handler) getAgent(c *gin.Context) {
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	resp := toAgentResponse(row)
	resp.CurrentUserRole = h.resolveCallerRole(c, row)
	// Echo bound capability refs so the Web ConfigTab can pre-fill selections.
	if skills, err := h.store.ListSkillRefs(c.Request.Context(), row.AgentID); err == nil {
		resp.Skills = skills
	} else {
		h.logger.Warn("list skill refs failed", "agent_id", row.AgentID, "error", err)
	}
	if mcps, err := h.store.ListMCPRefs(c.Request.Context(), row.AgentID); err == nil {
		resp.MCPServers = mcps
	} else {
		h.logger.Warn("list mcp refs failed", "agent_id", row.AgentID, "error", err)
	}
	respond(c, http.StatusOK, resp)
}

// loadAgent resolves :name to an agent_id and returns the live row. It is the
// shared read path for get/patch/lifecycle/duplicate/export.
func (h *Handler) loadAgent(c *gin.Context) (agent.AgentRow, bool) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return agent.AgentRow{}, false
	}
	row, err := h.store.GetAgentByID(c.Request.Context(), agentID)
	if err != nil {
		httperr.Respond(c, err)
		return agent.AgentRow{}, false
	}
	if row.DeletedAt != nil {
		httperr.Respond(c, agent.ErrAgentNotFound)
		return agent.AgentRow{}, false
	}
	return row, true
}

// updateAgent handles PATCH /api/agents/{name}. Applies the whitelist of mutable
// fields (agent_id/team_id/status/created_by/deleted_at are ignored). visibility
// requires Agent Admin or Team Owner (internal second check). model_name is
// validated against team_models. tool_groups is validated against registered
// groups and triggers loader.Invalidate on success.
func (h *Handler) updateAgent(c *gin.Context) {
	var req agent.UpdateAgentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, agent.ErrInvalidRequestBody)
		return
	}
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	if !h.authorizeAndValidatePatch(c, row, req) {
		return
	}

	updated, err := h.store.UpdateAgent(c.Request.Context(), row.AgentID, buildUpdateParams(req, row))
	if err != nil {
		if isUniqueViolation(err) {
			httperr.Respond(c, agent.ErrAgentNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	// Invalidate the capability cache only when tool_groups actually changed.
	if req.ToolGroups != nil {
		h.invalidate(row.AgentID)
	}
	// Rebuild the A2A Agent Card when a card-bearing field changed (name /
	// description / visibility). tool_groups does not appear in the card, so it
	// does not trigger a rebuild (spec: PATCH 不影响 card 字段时不刷新). Best-
	// effort: a failure is WARN'd inside RebuildCard and does not block PATCH.
	if h.cardRebuild != nil && patchTouchesCard(req) {
		h.cardRebuild.RebuildCard(c.Request.Context(), row.AgentID)
	}
	respond(c, http.StatusOK, toAgentResponse(updated))
}

// patchTouchesCard reports whether the PATCH request changes a field that
// appears in the A2A Agent Card (name / description / visibility). skills are
// linked via a separate PUT endpoint (which also triggers a rebuild).
func patchTouchesCard(req agent.UpdateAgentRequest) bool {
	return req.Name != nil || req.Description != nil || req.Visibility != nil
}

// authorizeAndValidatePatch runs the PATCH preconditions: visibility second
// check, field validation, model_name existence, tool_groups registration. On
// any failure it responds and returns false.
func (h *Handler) authorizeAndValidatePatch(c *gin.Context, row agent.AgentRow, req agent.UpdateAgentRequest) bool {
	if req.Visibility != nil && !h.canChangeVisibility(c, row) {
		httperr.Respond(c, agent.ErrAgentRoleDeniedVisibility)
		return false
	}
	if err := validatePatchFields(req); err != nil {
		httperr.Respond(c, err)
		return false
	}
	if req.ModelName != nil && *req.ModelName != "" {
		exists, err := h.store.TeamModelExists(c.Request.Context(), row.TeamID, *req.ModelName)
		if err != nil {
			httperr.Respond(c, err)
			return false
		}
		if !exists {
			httperr.Respond(c, agent.ErrModelNotAvailable.WithDetail("model_name", *req.ModelName))
			return false
		}
	}
	if req.ToolGroups != nil {
		if err := h.validateToolGroups(*req.ToolGroups); err != nil {
			httperr.Respond(c, err)
			return false
		}
	}
	return true
}

// validatePatchFields validates the shape of the patch's mutable fields (name,
// avatar, reasoning_effort, visibility). Returns the first error or nil.
func validatePatchFields(req agent.UpdateAgentRequest) error {
	if req.Name != nil {
		if err := agent.ValidateName(*req.Name); err != nil {
			return err
		}
	}
	if req.Avatar != nil {
		if err := agent.ValidateAvatar(*req.Avatar); err != nil {
			return err
		}
	}
	if req.ReasoningEffort != nil && !agent.IsValidReasoning(*req.ReasoningEffort) {
		return httperr.New(http.StatusBadRequest, "invalid_reasoning_effort", "reasoning_effort must be low, medium, or high")
	}
	if req.Visibility != nil && !agent.IsValidVisibility(*req.Visibility) {
		return httperr.New(http.StatusBadRequest, "invalid_visibility", "visibility must be private or public")
	}
	return nil
}

// canChangeVisibility reports whether the caller may change the agent's
// visibility: Agent Admin, Team Owner, or platform admin (spec: PATCH visibility
// 二次权限校验). The rbac middleware already admitted admin+write; a plain Write
// user is rejected here.
func (h *Handler) canChangeVisibility(c *gin.Context, row agent.AgentRow) bool {
	if middleware.IsPlatformAdmin(c) {
		return true
	}
	uid := h.userID(c)
	// Team Owner short-circuit.
	if owner, err := h.rbacStore.IsTeamOwner(c.Request.Context(), row.TeamID, uid); err == nil && owner {
		return true
	}
	// Agent Admin.
	if role, err := h.rbacStore.GetAgentMemberRole(c.Request.Context(), row.AgentID, uid); err == nil && role == rbac.AgentRoleAdmin {
		return true
	}
	return false
}

// resolveCallerRole returns the calling user's effective agent role for the
// AgentResponse.current_user_role field (add-web-agent-detail-tabs). Platform
// admin and Team Owner both short-circuit to AgentRoleAdmin (owner bypasses
// agent-level RBAC). Falls back to the agent_members role, or "" when the
// caller has no resolvable membership (rare — the rbac middleware would have
// 403'd first on a non-owner).
func (h *Handler) resolveCallerRole(c *gin.Context, row agent.AgentRow) string {
	if middleware.IsPlatformAdmin(c) {
		return rbac.AgentRoleAdmin
	}
	uid := h.userID(c)
	if owner, err := h.rbacStore.IsTeamOwner(c.Request.Context(), row.TeamID, uid); err == nil && owner {
		return rbac.AgentRoleAdmin
	}
	role, err := h.rbacStore.GetAgentMemberRole(c.Request.Context(), row.AgentID, uid)
	if err != nil {
		return ""
	}
	return role
}

// buildUpdateParams maps the patch request to store params, carrying current
// values for unchanged fields is unnecessary (the store loads current itself),
// so only set fields are populated.
func buildUpdateParams(req agent.UpdateAgentRequest, current agent.AgentRow) agent.UpdateAgentParams {
	p := agent.UpdateAgentParams{}
	p.Name = req.Name
	p.Description = req.Description
	p.Soul = req.Soul
	p.Avatar = req.Avatar
	p.ModelName = req.ModelName
	p.ThinkingEnabled = req.ThinkingEnabled
	p.ReasoningEffort = req.ReasoningEffort
	p.Visibility = req.Visibility
	p.SubagentEnabled = req.SubagentEnabled
	p.MaxConcurrentSubagents = req.MaxConcurrentSubagents
	p.ExtraConfig = req.ExtraConfig
	if req.ToolGroups != nil {
		p.ToolGroupsSet = true
		p.ToolGroups = *req.ToolGroups
	}
	return p
}

// deleteAgent handles DELETE /api/agents/{name}. Soft-deletes (deleted_at=NOW());
// the agent disappears from every list/detail immediately (spec: 软删除立即不可见).
func (h *Handler) deleteAgent(c *gin.Context) {
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	if err := h.store.SoftDelete(c.Request.Context(), row.AgentID); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.rbac.InvalidateAgent(row.AgentID, h.userID(c))
	c.Status(http.StatusNoContent)
}
