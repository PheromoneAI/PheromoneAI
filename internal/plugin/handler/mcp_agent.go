package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/plugin"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// --- MCP CRUD ------------------------------------------------------------

func (h *Handler) listMCPServers(c *gin.Context) {
	includeDisabled := h.isAdmin(c) && c.Query("include_disabled") == "true"
	rows, err := h.store.ListMCPServers(c.Request.Context(), includeDisabled)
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
	c.JSON(http.StatusOK, toMCPServerResponse(row))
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
	// Validate every skill exists and is enabled. A missing referenced skill is a
	// 400 (the request body names a resource that does not exist), not a 404 —
	// the agent itself exists.
	for _, sid := range req {
		if _, err := h.store.GetSkill(c.Request.Context(), sid); err != nil {
			if isNotFound(err) {
				httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_not_found", "referenced skill does not exist").WithDetail("skill_id", sid))
				return
			}
			httperr.Respond(c, err)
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
		if _, err := h.store.GetMCPServer(c.Request.Context(), item.McpServerID); err != nil {
			if isNotFound(err) {
				httperr.Respond(c, httperr.New(http.StatusBadRequest, "mcp_not_found", "referenced mcp server does not exist").WithDetail("mcp_server_id", item.McpServerID))
				return
			}
			httperr.Respond(c, err)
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
		CreatedAt:         formatTime(r.CreatedAt),
		UpdatedAt:         formatTime(r.UpdatedAt),
	}
}
