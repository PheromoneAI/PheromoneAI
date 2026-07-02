// Package handler mounts the memory management API on the admin JWT group.
// Routes: GET /api/agents/:name/memories (read+), DELETE (admin),
// POST .../extract (admin). The handler resolves :name → agent_id via the rbac
// store (the middleware does not expose it, same pattern as sandbox/join), then
// enforces RequireAgentRole at the route level.
package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Handler serves the memory management endpoints.
type Handler struct {
	store     memory.Store
	queue     memory.Queue // for the manual-extract endpoint (ZADD score=now)
	rbacStore rbac.Store   // resolves :name → agent_id
	logger    *slog.Logger
}

// NewHandler builds a memory Handler. queue may be nil (the extract endpoint
// returns 503 when it is, e.g. memory disabled).
func NewHandler(store memory.Store, queue memory.Queue, rbacStore rbac.Store, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{store: store, queue: queue, rbacStore: rbacStore, logger: logger}
}

// Register mounts the memory routes onto the admin JWT group. GET requires
// read+; DELETE + POST extract require admin.
func (h *Handler) Register(g *gin.RouterGroup, r *rbac.RBAC) {
	agents := g.Group("/api/agents/:name/memories")
	agents.GET("", r.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.ListMemories)
	agents.DELETE("", r.RequireAgentRole(rbac.AgentRoleAdmin), h.DeleteMemories)
	agents.POST("/extract", r.RequireAgentRole(rbac.AgentRoleAdmin), h.ExtractNow)
}

// memoryDTO is one memory row projected for the API (no embedding — vectors are
// large and must not leak to clients).
type memoryDTO struct {
	ID           int64   `json:"id"`
	MemoryType   string  `json:"memory_type"`
	FactCategory *string `json:"fact_category,omitempty"`
	Content      string  `json:"content"`
	Confidence   float64 `json:"confidence"`
	SourceThread *string `json:"source_thread_id,omitempty"`
	UpdatedAt    string  `json:"updated_at"`
}

// memoriesResponse groups memories by type for the API.
type memoriesResponse struct {
	UID     string      `json:"uid"`
	AgentID string      `json:"agent_id"`
	Items   []memoryDTO `json:"items"`
}

// ListMemories handles GET /api/agents/:name/memories?uid={uid}. Returns the
// (uid, agent_id) memories without embeddings.
func (h *Handler) ListMemories(c *gin.Context) {
	agentID, ok := h.resolveAgent(c)
	if !ok {
		return
	}
	uid := c.Query("uid")
	if uid == "" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "missing_uid", "uid query parameter is required"))
		return
	}
	rows, err := h.store.SelectRecentMemories(c.Request.Context(), uid, agentID, 200)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	items := make([]memoryDTO, 0, len(rows))
	for _, r := range rows {
		items = append(items, toDTO(r))
	}
	c.JSON(http.StatusOK, memoriesResponse{UID: uid, AgentID: agentID, Items: items})
}

// DeleteMemories handles DELETE /api/agents/:name/memories?uid={uid}. Clears all
// memories for (uid, agent_id) + writes an audit WARN.
func (h *Handler) DeleteMemories(c *gin.Context) {
	agentID, ok := h.resolveAgent(c)
	if !ok {
		return
	}
	uid := c.Query("uid")
	if uid == "" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "missing_uid", "uid query parameter is required"))
		return
	}
	n, err := h.store.DeleteMemoriesByUserAgent(c.Request.Context(), uid, agentID)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	h.logger.Warn("memories_deleted", "agent_id", agentID, "uid", uid, "rows", n, "operator_user_id", userIDFromContext(c))
	c.Status(http.StatusNoContent)
}

// ExtractNow handles POST /api/agents/:name/memories/extract?uid={uid}. Enqueues
// the (uid, agent_id) with score=now so the extractor picks it up immediately.
// Returns 202 Accepted.
func (h *Handler) ExtractNow(c *gin.Context) {
	agentID, ok := h.resolveAgent(c)
	if !ok {
		return
	}
	uid := c.Query("uid")
	if uid == "" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "missing_uid", "uid query parameter is required"))
		return
	}
	if h.queue == nil {
		httperr.Respond(c, httperr.New(http.StatusServiceUnavailable, "memory_disabled", "memory queue is not configured"))
		return
	}
	// score=now → debounce 0 (immediately due). The extractor's Claim will pick
	// it up on the next tick.
	if err := h.queue.Enqueue(c.Request.Context(), uid, agentID, 0); err != nil {
		h.logger.Warn("memory_manual_extract_failed", "agent_id", agentID, "uid", uid, "error", err)
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	c.Status(http.StatusAccepted)
}

// resolveAgent maps :name → agent_id. Soft-deleted agents 404; ambiguous names
// 400 (same path as sandbox/join).
func (h *Handler) resolveAgent(c *gin.Context) (string, bool) {
	name := c.Param("name")
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), rbac.ResolveAgentParams{Name: name})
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

// toDTO projects a memory.Memory to the embedding-free API DTO.
func toDTO(m memory.Memory) memoryDTO {
	return memoryDTO{
		ID:           m.ID,
		MemoryType:   m.MemoryType,
		FactCategory: m.FactCategory,
		Content:      m.Content,
		Confidence:   m.Confidence,
		SourceThread: m.SourceThreadID,
		UpdatedAt:    m.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

// userIDFromContext reads the authenticated user id from the JWT context. It
// returns "" when absent (audit logs record an empty operator for any bypass).
func userIDFromContext(c *gin.Context) string {
	if v, ok := c.Get("user_id"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
