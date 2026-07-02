package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"

	"github.com/prometheus/client_golang/prometheus"
)

// SessionIDPrefix is the prefix for a2a session ids (== thread_id).
const SessionIDPrefix = "a2a-session-"

// sessionRandomBytes is the CSPRNG length for the session id body (base62 → ~16 chars).
const sessionRandomBytes = 12

// Handler serves the Gateway A2A endpoints. It holds the read/write surfaces
// (card, discover, a2a runs) + the cancel helper (reuses run.CancelStore +
// streambridge Publisher, same as the external cancel endpoint) + the RBAC store
// (for .well-known / tasks/get visibility checks when a user JWT called).
type Handler struct {
	cardStore     a2a.CardEndpointStore
	discoverStore a2a.DiscoverStore
	runStore      a2a.A2ARunStore
	cancelStore   run.CancelStore
	publisher     CancelPublisher
	rbacStore     rbac.Store
	creator       *run.Creator
	metrics       a2a.Metrics
	gatewayBase   string // external base URL for Agent Card url field
	logger        interface{ Warn(msg string, args ...any) }
}

// CancelPublisher is the streambridge Publisher subset the cancel endpoint needs
// (PublishCancel only). streambridge.Publisher satisfies it.
type CancelPublisher interface {
	PublishCancel(ctx context.Context, runID string) error
}

// HandlerConfig carries the Handler's dependencies + overrides.
type HandlerConfig struct {
	CardStore     a2a.CardEndpointStore
	DiscoverStore a2a.DiscoverStore
	RunStore      a2a.A2ARunStore
	CancelStore   run.CancelStore
	Publisher     CancelPublisher
	RBACStore     rbac.Store
	Creator       *run.Creator
	Metrics       a2a.Metrics
	GatewayBase   string
	Logger        interface{ Warn(msg string, args ...any) }
}

// NewHandler builds the A2A Handler.
func NewHandler(cfg HandlerConfig) *Handler {
	h := &Handler{
		cardStore:     cfg.CardStore,
		discoverStore: cfg.DiscoverStore,
		runStore:      cfg.RunStore,
		cancelStore:   cfg.CancelStore,
		publisher:     cfg.Publisher,
		rbacStore:     cfg.RBACStore,
		creator:       cfg.Creator,
		metrics:       cfg.Metrics,
		gatewayBase:   strings.TrimRight(cfg.GatewayBase, "/"),
		logger:        cfg.Logger,
	}
	if h.metrics == nil {
		h.metrics = a2a.NoopMetrics()
	}
	return h
}

// Register mounts the A2A endpoints onto g behind the A2AAuth middleware. The
// /a2a/* group + /agents/:agent_id/.well-known/agent-card.json paths follow
// ARCHITECTURE §2 (gateway table).
func (h *Handler) Register(g *gin.RouterGroup, auth gin.HandlerFunc) {
	a2aGroup := g.Group("/a2a")
	a2aGroup.Use(auth)
	a2aGroup.POST("/tasks/send", h.SendTask)
	a2aGroup.POST("/tasks/get", h.GetTask)
	a2aGroup.POST("/tasks/cancel", h.CancelTask)
	a2aGroup.GET("/agents", h.ListAgents)

	// .well-known sits at /agents/:agent_id/.well-known/agent-card.json (NOT
	// under /a2a), also behind A2AAuth (JWT or Service Token, per spec).
	wk := g.Group("/agents/:agent_id/.well-known")
	wk.Use(auth)
	wk.GET("/agent-card.json", h.GetAgentCard)
}

// --- GET /agents/:agent_id/.well-known/agent-card.json ---------------------

func (h *Handler) GetAgentCard(c *gin.Context) {
	agentID := c.Param("agent_id")
	row, err := h.cardStore.GetAgentForCard(c.Request.Context(), agentID)
	if err != nil {
		respondErr(c, err)
		return
	}
	if row.DeletedAt != nil {
		respondErr(c, a2a.ErrA2ATargetNotFound)
		return
	}
	if !h.callerCanSeeAgent(c, row.Visibility, row.TeamID) {
		respondErr(c, a2a.ErrAgentNotVisible)
		return
	}
	if len(row.Card) == 0 {
		// Card not yet built (agent published before A2A, or rebuild failed).
		// Rebuild on demand so the endpoint is never empty.
		card := a2a.MaybeRebuildAgentCard(c.Request.Context(), h.cardStore, agentID, h.gatewayBase, nil)
		if len(card) == 0 {
			respondErr(c, a2a.ErrA2ATargetNotFound)
			return
		}
		_ = h.cardStore.UpdateAgentCard(c.Request.Context(), agentID, card)
		row.Card = card
	}
	c.Data(http.StatusOK, "application/json", row.Card)
}

// --- GET /a2a/agents -------------------------------------------------------

func (h *Handler) ListAgents(c *gin.Context) {
	filter := a2a.DiscoverFilter{
		CallerAgentID: callerAgentID(c),
		CallerTeamID:  callerTeamID(c),
		Skill:         c.Query("skill"),
		Keyword:       c.Query("keyword"),
	}
	// A user JWT caller has no caller_team_id; resolve it from the user's team
	// membership would need an extra lookup — v0.1 treats a user JWT as a
	// public-only catalog viewer (CallerTeamID empty → public-only in the SQL).
	agents, err := h.discoverStore.DiscoverAgents(c.Request.Context(), filter)
	if err != nil {
		respondErr(c, err)
		return
	}
	respond(c, http.StatusOK, gin.H{"agents": agents})
}

// callerCanSeeAgent enforces the visibility rule for .well-known / card reads:
// public → any authenticated caller; private → caller in the same team. A
// Service-Token caller carries team_id; a Bearer/HMAC caller's team is resolved
// from the agent row only when needed (v0.1: a Bearer/HMAC caller is the target
// agent's own team by the agent_mismatch check, so we treat them as same-team).
func (h *Handler) callerCanSeeAgent(c *gin.Context, visibility, agentTeamID string) bool {
	if visibility == "public" {
		return true
	}
	// private: caller must be in the same team.
	if tid := callerTeamID(c); tid != "" {
		return tid == agentTeamID
	}
	// No team in context (JWT user or Bearer/HMAC). A JWT user must be in the
	// agent's team; resolve via RBAC (GetTeamMemberRole — any role = member). A
	// Bearer/HMAC caller is the credential's own agent — same team by definition
	// (credentials are agent-scoped).
	if uid := callerUserID(c); uid != "" && h.rbacStore != nil {
		role, err := h.rbacStore.GetTeamMemberRole(c.Request.Context(), agentTeamID, uid)
		if err != nil || role == "" {
			return false
		}
		return true
	}
	// Bearer/HMAC caller (authMethod bearer/hmac, no uid): treat as same-team.
	m := authMethod(c)
	return m == "bearer" || m == "hmac"
}

// --- helpers ---------------------------------------------------------------

// respondErr renders an *httperr.Error (or 500) and aborts. pgx.ErrNoRows maps
// to a2a.ErrA2ATargetNotFound when not already an httperr.
func respondErr(c *gin.Context, err error) {
	var he *httperr.Error
	if errors.As(err, &he) {
		c.AbortWithStatusJSON(he.Status, gin.H{
			"error":    he.Code,
			"message":  he.Message,
			"trace_id": c.GetString("trace_id"),
		})
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		he = a2a.ErrA2ATargetNotFound
		c.AbortWithStatusJSON(he.Status, gin.H{
			"error":    he.Code,
			"message":  he.Message,
			"trace_id": c.GetString("trace_id"),
		})
		return
	}
	c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
		"error":    "internal",
		"message":  "internal error",
		"trace_id": c.GetString("trace_id"),
	})
}

// respond writes a JSON success body.
func respond(c *gin.Context, status int, body any) {
	c.JSON(status, body)
}

// SetMetrics wires the A2A Prometheus instruments on the server's registry,
// called from the cmd main's mount closure (the registry is owned by the
// server, constructed after the handler). Before this call the handler is noop
// on metrics. reg may be nil (metrics stay noop).
func (h *Handler) SetMetrics(reg *prometheus.Registry) {
	h.metrics = a2a.NewMetrics(reg)
}

// newSessionID generates "a2a-session-{base62(12)}".
func newSessionID() (string, error) {
	body, err := crypto.RandomBase62(sessionRandomBytes)
	if err != nil {
		return "", err
	}
	return SessionIDPrefix + body, nil
}

// marshalInput builds the runs.input JSONB for an a2a task: a single user
// message carrying the caller's message text.
func marshalInput(message string) []byte {
	b, _ := json.Marshal([]run.Message{{Role: "user", Content: message}})
	return b
}

// Ensure json import is used (marshalInput + future body parses).
var _ = json.Marshal
