package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// --- Admin review console (all routes RequirePlatformAdmin, mounted in Register) ---
//
// These endpoints operate on the review lifecycle (status) and the take-down
// switch (enabled) of skills_registry / mcp_servers rows. They are distinct
// from the public /api/skills and /api/mcp-servers routes: admins see every
// status (including pending/rejected), review pending items, take published
// items down (and put them back), and force-delete with link cleanup.

// adminListSkills lists every skill regardless of status (admin console).
func (h *Handler) adminListSkills(c *gin.Context) {
	rows, err := h.store.ListSkills(c.Request.Context(), plugin.ScopeAll, "")
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]plugin.SkillResponse, 0, len(rows))
	for _, r := range rows {
		items = append(items, toSkillResponse(r))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// adminReviewSkill flips a pending skill → published/rejected.
func (h *Handler) adminReviewSkill(c *gin.Context) {
	row, err := h.store.GetSkill(c.Request.Context(), h.sid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if row.Status != plugin.StatusPending {
		httperr.Respond(c, plugin.ErrInvalidState.WithDetail("current_status", row.Status))
		return
	}
	var req plugin.ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "action must be approve or reject"))
		return
	}
	updated, err := h.store.ReviewSkill(c.Request.Context(), row.SkillID, h.userID(c), req.Action, req.Reason)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	h.logger.Info("skill_reviewed", "skill_id", row.SkillID, "action", req.Action, "operator", h.userID(c))
	c.JSON(http.StatusOK, toSkillResponse(updated))
}

// adminSkillVisibility toggles enabled (take-down switch).
func (h *Handler) adminSkillVisibility(c *gin.Context) {
	var req plugin.VisibilityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	updated, err := h.store.SetSkillVisibility(c.Request.Context(), h.sid(c), req.Enabled)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, toSkillResponse(updated))
}

// adminDeleteSkill force-deletes a skill (clears agent links first).
func (h *Handler) adminDeleteSkill(c *gin.Context) {
	row, err := h.store.GetSkill(c.Request.Context(), h.sid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := h.store.DeleteAgentSkills(c.Request.Context(), row.SkillID); err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := h.store.DeleteSkill(c.Request.Context(), row.SkillID); err != nil {
		httperr.Respond(c, err)
		return
	}
	_ = h.os.Delete(c.Request.Context(), row.StorageURL)
	h.logger.Warn("skill_admin_deleted", "skill_id", row.SkillID, "operator", h.userID(c))
	c.Status(http.StatusNoContent)
}

// --- MCP admin ---

func (h *Handler) adminListMCPs(c *gin.Context) {
	rows, err := h.store.ListMCPServers(c.Request.Context(), plugin.ScopeAll, "")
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

// adminGetMCPFull returns the decrypted full config for review. Sensitive
// header values are decrypted into HeadersFull; the redacted Headers map is
// still echoed so the response shape matches the public detail.
func (h *Handler) adminGetMCPFull(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	resp := toMCPServerResponse(row)
	full := plugin.MCPServerFullResponse{MCPServerResponse: resp}
	full.HeadersFull = decryptMCPHeaders(row.Headers, h.cipher, h.logger)
	c.JSON(http.StatusOK, full)
}

func (h *Handler) adminReviewMCP(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if row.Status != plugin.StatusPending {
		httperr.Respond(c, plugin.ErrInvalidState.WithDetail("current_status", row.Status))
		return
	}
	var req plugin.ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "action must be approve or reject"))
		return
	}
	updated, err := h.store.ReviewMCPServer(c.Request.Context(), row.McpServerID, h.userID(c), req.Action, req.Reason)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	h.logger.Info("mcp_reviewed", "mcp_server_id", row.McpServerID, "action", req.Action, "operator", h.userID(c))
	c.JSON(http.StatusOK, toMCPServerResponse(updated))
}

func (h *Handler) adminMCPVisibility(c *gin.Context) {
	var req plugin.VisibilityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	updated, err := h.store.SetMCPVisibility(c.Request.Context(), h.mcpIDParam(c), req.Enabled)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, toMCPServerResponse(updated))
}

func (h *Handler) adminDeleteMCP(c *gin.Context) {
	row, err := h.store.GetMCPServer(c.Request.Context(), h.mcpIDParam(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := h.store.DeleteAgentMCPServers(c.Request.Context(), row.McpServerID); err != nil {
		httperr.Respond(c, err)
		return
	}
	if err := h.store.DeleteMCPServer(c.Request.Context(), row.McpServerID); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.logger.Warn("mcp_admin_deleted", "mcp_server_id", row.McpServerID, "operator", h.userID(c))
	c.Status(http.StatusNoContent)
}

// decryptMCPHeaders decrypts {"_encrypted":true,"value":"..."} entries into
// plaintext. Used by the admin full-config view so a reviewer can see the
// actual secret values before approving. Malformed/undecryptable entries are
// left as-is with a WARN. Mirrors plugin.decryptHeaders (unexported there).
func decryptMCPHeaders(headers map[string]any, cipher *crypto.Cipher, logger interface{ Warn(string, ...any) }) map[string]any {
	if len(headers) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(headers))
	for k, v := range headers {
		m, ok := v.(map[string]any)
		if !ok {
			out[k] = v
			continue
		}
		if marked, _ := m[plugin.EncryptedMarker].(bool); !marked {
			out[k] = v
			continue
		}
		ct, _ := m["value"].(string)
		plain, err := cipher.DecryptString(ct)
		if err != nil {
			logger.Warn("mcp header decrypt failed; leaving ciphertext", "header", k, "error", err)
			out[k] = v
			continue
		}
		out[k] = plain
	}
	return out
}
