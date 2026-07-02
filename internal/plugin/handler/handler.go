// Package handler serves the admin plugin routes: Skill/MCP registry CRUD and
// the agent capability-link endpoints (skills / mcp-servers / tool-groups). It
// is the admin-side companion to the worker-side loader (internal/plugin).
//
// Routes mount on the JWT-protected group; sub-groups are guarded by rbac
// (RequirePlatformAdmin for MCP writes; RequireAgentRole for capability links).
// Skill writes are source-aware (platform admin → builtin, else organization
// with created_by ownership) and decided at the business layer.
package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Handler serves all /api/skills, /api/mcp-servers, and
// /api/teams/:tid/agents/:name/{skills,mcp-servers,tool-groups} routes.
type Handler struct {
	store     plugin.Store
	rbac      *rbac.RBAC // guards MCP + agent-capability sub-groups (shared cache)
	rbacStore rbac.Store // resolves agent name→id (the middleware does not expose it)
	os        storage.ObjectStore
	cipher    *crypto.Cipher
	loader    *plugin.Loader // nil on admin (worker owns the loader)
	rdb       *redisstore.Client
	skillID   func() (string, error)
	mcpID     func() (string, error)
	logger    *slog.Logger
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// SkillIDGen / MCPIDGen generate the random suffix of a new id. Default to
	// crypto.RandomBase62(6). Tests inject a deterministic gen.
	SkillIDGen func() (string, error)
	MCPIDGen   func() (string, error)
	Logger     *slog.Logger
}

// NewHandler builds a plugin handler. rbac guards the MCP and agent-capability
// sub-groups (shared with the rest of admin); rbacStore resolves agent name→id
// (the rbac middleware resolves internally and does not expose agent_id). os
// uploads SKILL.md; cipher encrypts MCP headers; loader is nil on admin (the
// worker owns it) and nil-safe when absent; rdb publishes cross-process
// invalidation.
func NewHandler(store plugin.Store, rbacMW *rbac.RBAC, rbacStore rbac.Store, os storage.ObjectStore, cipher *crypto.Cipher, loader *plugin.Loader, rdb *redisstore.Client, cfg HandlerConfig) *Handler {
	h := &Handler{store: store, rbac: rbacMW, rbacStore: rbacStore, os: os, cipher: cipher, loader: loader, rdb: rdb,
		skillID: cfg.SkillIDGen, mcpID: cfg.MCPIDGen, logger: cfg.Logger}
	if h.skillID == nil {
		h.skillID = defaultSkillIDGen
	}
	if h.mcpID == nil {
		h.mcpID = defaultMCPIDGen
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

// Register mounts every plugin route onto the JWT-protected group g.
func (h *Handler) Register(g *gin.RouterGroup) {
	skills := g.Group("/api/skills")
	skills.GET("", h.listSkills)
	skills.POST("", h.createSkill)
	skills.GET("/:sid", h.getSkill)
	skills.PUT("/:sid", h.updateSkill)
	skills.DELETE("/:sid", h.deleteSkill)

	mcps := g.Group("/api/mcp-servers")
	mcps.GET("", h.listMCPServers)
	mcps.POST("", h.createMCPServer) // any logged-in user uploads (pending); admin → published
	mcps.GET("/:id", h.getMCPServer)
	mcps.PUT("/:id", h.updateMCPServer)    // creator (pending) or admin
	mcps.DELETE("/:id", h.deleteMCPServer) // creator (pending) or admin

	// Agent capability links use team/name two-segment naming (GitHub owner/repo
	// style): name is unique within a team, so resolution is unambiguous.
	agentCaps := g.Group("/api/teams/:tid/agents/:name")
	agentCaps.PUT("/skills", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.putAgentSkills)
	agentCaps.PUT("/mcp-servers", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.putAgentMCPServers)
	agentCaps.PATCH("/tool-groups", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite), h.patchAgentToolGroups)

	// Admin review console: every route requires platform admin. Review/visibility
	// operate on the registry's status/enabled; admin delete force-removes links.
	adminSkills := g.Group("/api/admin/skills", h.rbac.RequirePlatformAdmin())
	adminSkills.GET("", h.adminListSkills)
	adminSkills.POST("/:sid/review", h.adminReviewSkill)
	adminSkills.PATCH("/:sid/visibility", h.adminSkillVisibility)
	adminSkills.DELETE("/:sid", h.adminDeleteSkill)

	adminMCPs := g.Group("/api/admin/mcp-servers", h.rbac.RequirePlatformAdmin())
	adminMCPs.GET("", h.adminListMCPs)
	adminMCPs.GET("/:id/full", h.adminGetMCPFull)
	adminMCPs.POST("/:id/review", h.adminReviewMCP)
	adminMCPs.PATCH("/:id/visibility", h.adminMCPVisibility)
	adminMCPs.DELETE("/:id", h.adminDeleteMCP)
}

// --- helpers -------------------------------------------------------------

func (h *Handler) userID(c *gin.Context) string     { return middleware.ParseUserID(c) }
func (h *Handler) isAdmin(c *gin.Context) bool      { return middleware.IsPlatformAdmin(c) }
func (h *Handler) sid(c *gin.Context) string        { return c.Param("sid") }
func (h *Handler) mcpIDParam(c *gin.Context) string { return c.Param("id") }

// resolveAgentID resolves the :name (scoped to :tid) to an agent_id via the
// rbac store. The rbac middleware already did this internally to enforce the
// role; we redo it here because the middleware does not expose agent_id.
func (h *Handler) resolveAgentID(c *gin.Context) (string, bool) {
	tid := c.Param("tid")
	name := c.Param("name")
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), rbac.ResolveAgentParams{
		Name:   name,
		TeamID: tid,
	})
	if err != nil {
		switch {
		case errors.Is(err, rbac.ErrNotFound):
			httperr.Respond(c, plugin.ErrAgentNotFound)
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
// may have no redis).
func (h *Handler) invalidate(agentID string) {
	if h.loader != nil {
		h.loader.Invalidate(agentID)
	}
	if h.rdb != nil {
		// Fire-and-forget; a failed publish degrades to the 60s TTL fallback.
		if err := h.rdb.Publish(context.Background(), invalidationChannel(agentID), "").Err(); err != nil {
			h.logger.Warn("agent capability invalidation publish failed", "agent_id", agentID, "error", err)
		}
	}
}

// invalidationChannel is the Redis Pub/Sub channel name for an agent's cache
// invalidation. Format: agent:{id}:invalidate.
func invalidationChannel(agentID string) string {
	return "agent:" + agentID + ":invalidate"
}

// validateTransport checks transport_type and its dependent fields.
func validateTransport(req plugin.CreateMCPServerRequest) error {
	switch req.TransportType {
	case plugin.TransportStdio:
		if req.Command == nil || *req.Command == "" {
			return plugin.ErrMCPInvalidTransport.WithDetail("reason", "stdio requires a non-empty command")
		}
	case plugin.TransportSSE, plugin.TransportStreamableHTTP:
		if req.ServerURL == nil || *req.ServerURL == "" {
			return plugin.ErrMCPInvalidURL.WithDetail("reason", "transport requires server_url")
		}
		if !isValidHTTPURL(*req.ServerURL) {
			return plugin.ErrMCPInvalidURL
		}
	default:
		return plugin.ErrMCPInvalidTransport
	}
	return nil
}

// isValidHTTPURL reports whether s is an http:// or https:// URL with a host.
func isValidHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return true
}

// --- Skill CRUD ----------------------------------------------------------

func (h *Handler) listSkills(c *gin.Context) {
	scope, owner := listScope(c, h)
	rows, err := h.store.ListSkills(c.Request.Context(), scope, owner)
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

func (h *Handler) getSkill(c *gin.Context) {
	row, err := h.store.GetSkill(c.Request.Context(), h.sid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	// Non-published items are visible only to their creator + platform admin.
	if row.Status != plugin.StatusPublished && !h.isAdmin(c) {
		if row.CreatedBy == nil || *row.CreatedBy != h.userID(c) {
			httperr.Respond(c, plugin.ErrSkillNotFound)
			return
		}
	}
	content, err := h.os.Get(c.Request.Context(), row.StorageURL)
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "skill_content_unavailable", "failed to fetch skill content"))
		return
	}
	resp := toSkillResponse(row)
	c.JSON(http.StatusOK, plugin.SkillDetailResponse{SkillResponse: resp, Content: string(content)})
}

func (h *Handler) createSkill(c *gin.Context) {
	upload, ok := h.parseSkillUpload(c)
	if !ok {
		return
	}

	// Decide source + status: platform admin → builtin/published (no created_by);
	// else → organization/pending (created_by tracked, awaits review).
	source := plugin.SkillSourceOrganization
	status := plugin.StatusPending
	var createdBy *string
	if h.isAdmin(c) {
		source = plugin.SkillSourceBuiltin
		status = plugin.StatusPublished
	} else {
		uid := h.userID(c)
		createdBy = &uid
	}

	row, ok := h.createSkillWithRetry(c, upload, source, status, createdBy)
	if !ok {
		return
	}
	h.logger.Info("skill_created", "skill_id", row.SkillID, "name", upload.name, "source", source, "status", status, "operator", h.userID(c))
	c.JSON(http.StatusCreated, plugin.CreateSkillResponse{SkillID: row.SkillID})
}

// skillUpload holds the parsed + validated fields of a create/update SKILL.md
// upload.
type skillUpload struct {
	data        []byte
	name        string
	description string
	version     string
	sha         string
	size        int64
}

// parseSkillUpload reads the multipart skill_md + form fields, validates the
// markdown, and returns the parsed upload. On any error it responds and returns
// ok=false so the caller can return early.
func (h *Handler) parseSkillUpload(c *gin.Context) (skillUpload, bool) {
	var u skillUpload
	fileHeader, err := c.FormFile("skill_md")
	if err != nil {
		httperr.Respond(c, plugin.ErrSkillInvalid.WithDetail("reason", "missing skill_md file"))
		return u, false
	}
	if fileHeader.Size > plugin.SkillMaxBytes {
		httperr.Respond(c, plugin.ErrSkillTooLarge)
		return u, false
	}
	file, err := fileHeader.Open()
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_invalid", "cannot open skill_md"))
		return u, false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, plugin.SkillMaxBytes+1))
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_invalid", "cannot read skill_md"))
		return u, false
	}
	if int64(len(data)) > plugin.SkillMaxBytes {
		httperr.Respond(c, plugin.ErrSkillTooLarge)
		return u, false
	}

	name := c.PostForm("name")
	if name == "" {
		httperr.Respond(c, plugin.ErrSkillInvalid.WithDetail("reason", "name is required"))
		return u, false
	}
	if len(name) > plugin.SkillNameMaxLen {
		httperr.Respond(c, plugin.ErrSkillInvalid.WithDetail("reason", "name too long"))
		return u, false
	}
	version := c.PostForm("version")
	if version == "" {
		version = "1.0.0"
	}

	_, _, sha, size, err := plugin.ValidateSkillMarkdown(data)
	if err != nil {
		httperr.Respond(c, err)
		return u, false
	}
	return skillUpload{
		data: data, name: name, description: c.PostForm("description"),
		version: version, sha: sha, size: size,
	}, true
}

// createSkillWithRetry uploads the SKILL.md and inserts the row, retrying once
// on an id collision. On error it responds and returns ok=false.
func (h *Handler) createSkillWithRetry(c *gin.Context, u skillUpload, source, status string, createdBy *string) (plugin.SkillRow, bool) {
	var row plugin.SkillRow
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		suffix, idErr := h.skillID()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate skill id"))
			return plugin.SkillRow{}, false
		}
		skillID := plugin.SkillIDPrefix + suffix
		storageURL, putErr := h.os.Put(c.Request.Context(), "", skillID+"/SKILL.md", u.data, "text/markdown")
		if putErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "skill_upload_failed", "failed to upload skill content"))
			return plugin.SkillRow{}, false
		}
		row, err = h.store.CreateSkill(c.Request.Context(), plugin.CreateSkillParams{
			SkillID:       skillID,
			Name:          u.name,
			Description:   u.description,
			Version:       u.version,
			SkillSource:   source,
			StorageURL:    storageURL,
			StorageSize:   &u.size,
			StorageSHA256: &u.sha,
			Enabled:       true,
			Status:        status,
			CreatedBy:     createdBy,
		})
		if err == nil {
			return row, true
		}
		if isUniqueViolation(err) && attempt == 0 {
			_ = h.os.Delete(c.Request.Context(), storageURL) // collision; delete and retry
			continue
		}
		httperr.Respond(c, err)
		return plugin.SkillRow{}, false
	}
	httperr.Respond(c, err)
	return plugin.SkillRow{}, false
}

func (h *Handler) updateSkill(c *gin.Context) {
	row, err := h.store.GetSkill(c.Request.Context(), h.sid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !h.canModifySkill(c, row) {
		httperr.Respond(c, httperr.New(http.StatusForbidden, "skill_forbidden", "only the creator or a platform admin can modify this skill"))
		return
	}

	patch := plugin.UpdateSkillParams{}
	// Optional re-upload of SKILL.md.
	if fileHeader, ferr := c.FormFile("skill_md"); ferr == nil {
		if fileHeader.Size > plugin.SkillMaxBytes {
			httperr.Respond(c, plugin.ErrSkillTooLarge)
			return
		}
		f, ferr := fileHeader.Open()
		if ferr != nil {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_invalid", "cannot open skill_md"))
			return
		}
		data, rerr := io.ReadAll(io.LimitReader(f, plugin.SkillMaxBytes+1))
		_ = f.Close()
		if rerr != nil {
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "skill_invalid", "cannot read skill_md"))
			return
		}
		if int64(len(data)) > plugin.SkillMaxBytes {
			httperr.Respond(c, plugin.ErrSkillTooLarge)
			return
		}
		_, _, sha, size, verr := plugin.ValidateSkillMarkdown(data)
		if verr != nil {
			httperr.Respond(c, verr)
			return
		}
		storageURL, putErr := h.os.Put(c.Request.Context(), "", row.SkillID+"/SKILL.md", data, "text/markdown")
		if putErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "skill_upload_failed", "failed to upload skill content"))
			return
		}
		_ = h.os.Delete(c.Request.Context(), row.StorageURL) // best-effort delete of old object
		patch.StorageURL = &storageURL
		patch.StorageSize = &size
		patch.StorageSHA256 = &sha
	}
	if v := c.PostForm("description"); v != "" {
		patch.Description = &v
	}
	if v := c.PostForm("version"); v != "" {
		patch.Version = &v
	}
	if v := c.PostForm("enabled"); v != "" {
		b := v == "true" || v == "1"
		patch.Enabled = &b
	}

	updated, err := h.store.UpdateSkill(c.Request.Context(), h.sid(c), patch)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	c.JSON(http.StatusOK, toSkillResponse(updated))
}

func (h *Handler) deleteSkill(c *gin.Context) {
	row, err := h.store.GetSkill(c.Request.Context(), h.sid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if !h.canModifySkill(c, row) {
		httperr.Respond(c, httperr.New(http.StatusForbidden, "skill_forbidden", "only the creator (pending) or a platform admin can delete this skill"))
		return
	}
	force := c.Query("force") == "true"
	count, err := h.store.CountAgentSkills(c.Request.Context(), row.SkillID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if count > 0 && !force {
		refs, _ := h.store.ListAgentsUsingSkill(c.Request.Context(), row.SkillID)
		if refs == nil {
			refs = []plugin.AgentRef{}
		}
		httperr.Respond(c, plugin.ErrResourceInUse.WithDetail("agent_count", count).WithDetail("agents", refs))
		return
	}
	if force && !h.isAdmin(c) {
		httperr.Respond(c, httperr.New(http.StatusForbidden, "skill_forbidden", "force delete requires platform admin"))
		return
	}
	if force {
		refs, _ := h.store.ListAgentsUsingSkill(c.Request.Context(), row.SkillID)
		if err := h.store.DeleteAgentSkills(c.Request.Context(), row.SkillID); err != nil {
			httperr.Respond(c, err)
			return
		}
		h.logger.Warn("skill_force_deleted", "skill_id", row.SkillID, "removed_agent_links", refs, "operator", h.userID(c))
	}
	if err := h.store.DeleteSkill(c.Request.Context(), row.SkillID); err != nil {
		httperr.Respond(c, err)
		return
	}
	_ = h.os.Delete(c.Request.Context(), row.StorageURL)
	c.Status(http.StatusNoContent)
}

// canModifySkill reports whether the current user may modify the skill: platform
// admin always; otherwise only the creator AND only while the skill is still
// pending (once published, edits require an admin — see review/visibility).
func (h *Handler) canModifySkill(c *gin.Context, row plugin.SkillRow) bool {
	if h.isAdmin(c) {
		return true
	}
	if row.SkillSource == plugin.SkillSourceBuiltin {
		return false
	}
	if row.Status != plugin.StatusPending {
		return false
	}
	return row.CreatedBy != nil && *row.CreatedBy == h.userID(c)
}
