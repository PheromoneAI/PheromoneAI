package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// --- MCP CRUD ------------------------------------------------------------

func (h *Handler) listMCPServers(c *gin.Context) {
	scope, owner := listScope(c, h)
	rows, err := h.store.ListMCPServers(c.Request.Context(), scope, owner)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]plugin.MCPServerResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, toMCPServerResponse(r))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (h *Handler) getMCPServer(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	// Non-published items are visible only to their creator + platform admin.
	if row.Status != plugin.StatusPublished && !h.isAdmin(c) {
		if row.CreatedBy == nil || *row.CreatedBy != h.userID(c) {
			httperr.Respond(c, plugin.ErrMCPNotFound)
			return
		}
	}
	c.JSON(http.StatusOK, toMCPServerResponse(row))
}

// canModifyMCP reports whether the current user may modify/delete the MCP
// server: platform admin always; otherwise only the creator AND only while
// still pending (once published, changes require an admin).
func (h *Handler) canModifyMCP(c *gin.Context, row plugin.MCPServerRow) bool {
	if h.isAdmin(c) {
		return true
	}
	if row.Status != plugin.StatusPending {
		return false
	}
	return row.CreatedBy != nil && *row.CreatedBy == h.userID(c)
}

func (h *Handler) createMCPServer(c *gin.Context) {
	var req plugin.CreateMCPServerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	if req.Name == "" || len(req.Name) > plugin.MCPNameMaxLen {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "name is required and must be <= 128 chars"))
		return
	}
	if err := validateTransport(req); err != nil {
		httperr.Respond(c, err)
		return
	}
	// Encrypt sensitive header fields before storage.
	encHeaders, err := encryptMCPHeaders(req.Headers, h.cipher)
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "mcp_encryption_failed", "failed to encrypt headers"))
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	// Admin uploads publish directly; everyone else is pending (awaits review).
	status := plugin.StatusPending
	var createdBy *string
	if h.isAdmin(c) {
		status = plugin.StatusPublished
	} else {
		uid := h.userID(c)
		createdBy = &uid
	}

	var row plugin.MCPServerRow
	for attempt := 0; attempt < 2; attempt++ {
		suffix, idErr := h.mcpID()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate mcp id"))
			return
		}
		mcpID := plugin.MCPServerIDPrefix + suffix
		row, err = h.store.CreateMCPServer(c.Request.Context(), plugin.CreateMCPServerParams{
			McpServerID:       mcpID,
			Name:              req.Name,
			Description:       req.Description,
			TransportType:     req.TransportType,
			Command:           req.Command,
			Args:              req.Args,
			Env:               req.Env,
			ServerURL:         req.ServerURL,
			Headers:           encHeaders,
			CallbackEnabled:   req.CallbackEnabled,
			CallbackParam:     req.CallbackParamName,
			ToolSearchEnabled: req.ToolSearchEnabled,
			Enabled:           enabled,
			Status:            status,
			CreatedBy:         createdBy,
		})
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			continue
		}
		httperr.Respond(c, err)
		return
	}
	h.logger.Info("mcp_server_created", "mcp_server_id", row.McpServerID, "name", req.Name, "operator", h.userID(c))
	c.JSON(http.StatusCreated, plugin.CreateMCPServerResponse{McpServerID: row.McpServerID})
}

func (h *Handler) updateMCPServer(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !h.canModifyMCP(c, row) {
		httperr.Respond(c, httperr.New(http.StatusForbidden, "mcp_forbidden", "only the creator (pending) or a platform admin can modify this mcp server"))
		return
	}
	var req plugin.CreateMCPServerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	// Use the request's transport if set, else keep current.
	tt := req.TransportType
	if tt == "" {
		tt = row.TransportType
	}
	checkReq := req
	checkReq.TransportType = tt
	if err := validateTransport(checkReq); err != nil {
		httperr.Respond(c, err)
		return
	}
	encHeaders, err := encryptMCPHeaders(req.Headers, h.cipher)
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "mcp_encryption_failed", "failed to encrypt headers"))
		return
	}

	patch := plugin.UpdateMCPServerParams{
		Description:       strPtrOrNil(req.Description),
		TransportType:     &tt,
		Command:           req.Command,
		Args:              sliceAnyPtr(req.Args),
		Env:               mapAnyPtr(req.Env),
		ServerURL:         req.ServerURL,
		Headers:           mapAnyPtr(encHeaders),
		CallbackEnabled:   &req.CallbackEnabled,
		CallbackParam:     req.CallbackParamName,
		ToolSearchEnabled: &req.ToolSearchEnabled,
	}
	if req.Enabled != nil {
		patch.Enabled = req.Enabled
	}

	updated, err := h.store.UpdateMCPServer(c.Request.Context(), h.mcpIDParam(c), patch)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, toMCPServerResponse(updated))
}

func (h *Handler) deleteMCPServer(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !h.canModifyMCP(c, row) {
		httperr.Respond(c, httperr.New(http.StatusForbidden, "mcp_forbidden", "only the creator (pending) or a platform admin can delete this mcp server"))
		return
	}
	force := c.Query("force") == "true"
	count, err := h.store.CountAgentMCPServers(c.Request.Context(), row.McpServerID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if count > 0 && !force {
		refs, _ := h.store.ListAgentsUsingMCPServer(c.Request.Context(), row.McpServerID)
		if refs == nil {
			refs = []plugin.AgentRef{}
		}
		httperr.Respond(c, plugin.ErrResourceInUse.WithDetail("agent_count", count).WithDetail("agents", refs))
		return
	}
	if force {
		refs, _ := h.store.ListAgentsUsingMCPServer(c.Request.Context(), row.McpServerID)
		if err := h.store.DeleteAgentMCPServers(c.Request.Context(), row.McpServerID); err != nil {
			httperr.Respond(c, err)
			return
		}
		h.logger.Warn("mcp_server_force_deleted", "mcp_server_id", row.McpServerID, "removed_agent_links", refs, "operator", h.userID(c))
	}
	if err := h.store.DeleteMCPServer(c.Request.Context(), row.McpServerID); err != nil {
		httperr.Respond(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// --- Agent capability links ----------------------------------------------

func (h *Handler) putAgentSkills(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req plugin.PutAgentSkillsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	// Validate every skill exists, is published, and is enabled. A missing or
	// non-publishable referenced skill is a 400 (the request body names a
	// resource that cannot be bound), not a 404 — the agent itself exists.
	for _, sid := range req {
		row, err := h.store.GetSkill(c.Request.Context(), sid)
		if err != nil {
			if isNotFound(err) {
				httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_not_found", "referenced skill does not exist or is not publishable").WithDetail("skill_id", sid))
				return
			}
			httperr.Respond(c, err)
			return
		}
		if row.Status != plugin.StatusPublished || !row.Enabled {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_not_found", "referenced skill is not published or is disabled").WithDetail("skill_id", sid).WithDetail("status", row.Status).WithDetail("enabled", row.Enabled))
			return
		}
	}
	if err := h.store.ReplaceAgentSkills(c.Request.Context(), agentID, req); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.invalidate(agentID)
	c.Status(http.StatusNoContent)
}

func (h *Handler) putAgentMCPServers(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req plugin.PutAgentMCPServersRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	for _, item := range req {
		row, err := h.store.GetMCPServer(c.Request.Context(), item.McpServerID)
		if err != nil {
			if isNotFound(err) {
				httperr.Respond(c, httperr.New(http.StatusBadRequest, "mcp_not_found", "referenced mcp server does not exist or is not publishable").WithDetail("mcp_server_id", item.McpServerID))
				return
			}
			httperr.Respond(c, err)
			return
		}
		if row.Status != plugin.StatusPublished || !row.Enabled {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "mcp_not_found", "referenced mcp server is not published or is disabled").WithDetail("mcp_server_id", item.McpServerID).WithDetail("status", row.Status).WithDetail("enabled", row.Enabled))
			return
		}
	}
	links := make([]plugin.AgentMCPLink, len(req))
	for i, item := range req {
		links[i] = plugin.AgentMCPLink(item) // identical field layout
	}
	if err := h.store.ReplaceAgentMCPServers(c.Request.Context(), agentID, links); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.invalidate(agentID)
	c.Status(http.StatusNoContent)
}

func (h *Handler) patchAgentToolGroups(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req plugin.PatchAgentToolGroupsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}

	// null → clear to NULL (all groups); [] → none; ["web"] → subset.
	if req.ToolGroups == nil {
		if err := h.store.UpdateAgentToolGroups(c.Request.Context(), agentID, nil, false); err != nil {
			httperr.Respond(c, err)
			return
		}
		h.invalidate(agentID)
		c.Status(http.StatusNoContent)
		return
	}

	// Validate every group name is registered.
	registered := make(map[string]bool, 0)
	for _, g := range plugin.ListGroups() {
		registered[g.Name] = true
	}
	for _, name := range *req.ToolGroups {
		if !registered[name] {
			httperr.Respond(c, plugin.ErrToolGroupUnknown.WithDetail("tool_group", name))
			return
		}
	}
	if err := h.store.UpdateAgentToolGroups(c.Request.Context(), agentID, *req.ToolGroups, true); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.invalidate(agentID)
	c.Status(http.StatusNoContent)
}

// --- response mappers ----------------------------------------------------

func toSkillResponse(r plugin.SkillRow) plugin.SkillResponse {
	allowed := r.AllowedTools
	if allowed == nil {
		allowed = []string{}
	}
	return plugin.SkillResponse{
		SkillID:       r.SkillID,
		Name:          r.Name,
		Description:   r.Description,
		Version:       r.Version,
		Source:        r.SkillSource,
		StorageSize:   r.StorageSize,
		StorageSHA256: r.StorageSHA256,
		License:       r.License,
		Compatibility: r.Compatibility,
		AllowedTools:  allowed,
		Enabled:       r.Enabled,
		Status:        r.Status,
		ReviewedAt:    formatPtrTime(r.ReviewedAt),
		RejectReason:  r.RejectReason,
		CreatedBy:     r.CreatedBy,
		CreatedAt:     formatTime(r.CreatedAt),
		UpdatedAt:     formatTime(r.UpdatedAt),
	}
}

func toMCPServerResponse(r plugin.MCPServerRow) plugin.MCPServerResponse {
	args := r.Args
	if args == nil {
		args = []any{}
	}
	env := r.Env
	if env == nil {
		env = map[string]any{}
	}
	headers := stripSensitiveHeaders(r.Headers)
	return plugin.MCPServerResponse{
		McpServerID:       r.McpServerID,
		Name:              r.Name,
		Description:       r.Description,
		TransportType:     r.TransportType,
		Command:           r.Command,
		Args:              args,
		Env:               env,
		ServerURL:         r.ServerURL,
		Headers:           headers,
		CallbackEnabled:   r.CallbackEnabled,
		CallbackParam:     r.CallbackParam,
		ToolSearchEnabled: r.ToolSearchEnabled,
		Enabled:           r.Enabled,
		Status:            r.Status,
		ReviewedAt:        formatPtrTime(r.ReviewedAt),
		RejectReason:      r.RejectReason,
		CreatedBy:         r.CreatedBy,
		CreatedAt:         formatTime(r.CreatedAt),
		UpdatedAt:         formatTime(r.UpdatedAt),
	}
}
