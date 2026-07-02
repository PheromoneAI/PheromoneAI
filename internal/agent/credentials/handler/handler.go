// Package handler implements the admin HTTP handlers for the Agent credentials
// subdomain: Bearer Token CRUD, AK/SK view/reveal/reset, and the
// /api/auth/verification-token helper for the SK reveal second factor. Routes
// mount on the JWT-protected group; sub-groups are guarded by rbac
// (RequireAgentRole admin). The gateway-side Authenticator middleware
// (Bearer/HMAC verification for /api/v1/*) lives in the parent credentials
// package, not here — admin never accepts external Bearer/HMAC creds.
//
// Per ARCHITECTURE §2 the credential endpoints use the single-segment :name
// path (/api/agents/:name/tokens, /api/agents/:name/access-key/...), the same
// form as the agent CRUD/lifecycle routes. The handler re-resolves :name →
// agent_id via the rbac store (the middleware does not expose agent_id).
package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// displayOnceWarning is the human-readable warning shown alongside a one-time
// secret (SK / bearer token) so the operator knows it will not be shown again.
const displayOnceWarning = "This secret is shown only once. Store it securely now; it cannot be retrieved later without re-issuing."

// Handler serves the /api/agents/:name/tokens and /api/agents/:name/access-key
// routes plus /api/auth/verification-token. rbac guards the agent-scoped routes
// (shared cache); rbacStore resolves agent name→id (the middleware does not
// expose agent_id, same pattern as the agent CRUD handler). rdb stores the
// short-lived verification_token for the SK reveal second factor.
type Handler struct {
	store     credentials.Store
	rbac      *rbac.RBAC
	rbacStore rbac.Store
	rdb       *redisstore.Client
	cipher    *crypto.Cipher
	logger    *slog.Logger
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// NewHandler builds a credentials Handler. store is the pg.CredentialStore;
// rbac is the shared RBAC instance; rbacStore resolves agent name→id; rdb
// stores verification_tokens; cipher decrypts the SK on reveal (shared
// PHEROMONEAI_CRYPTO_ENCRYPTION_KEY).
func NewHandler(store credentials.Store, r *rbac.RBAC, rbacStore rbac.Store, rdb *redisstore.Client, cipher *crypto.Cipher, cfg HandlerConfig) *Handler {
	h := &Handler{store: store, rbac: r, rbacStore: rbacStore, rdb: rdb, cipher: cipher, logger: cfg.Logger}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

// Register mounts the credential routes onto the JWT-protected group g.
// /api/auth/verification-token is also JWT-protected (login required) but not
// agent-scoped, so it sits at the top level of g.
func (h *Handler) Register(g *gin.RouterGroup) {
	// Verification-token helper (login required, not agent-scoped). Mounted on
	// the JWT group by the caller.
	g.POST("/api/auth/verification-token", h.issueVerificationToken)

	// Agent-scoped credential routes — guarded by agent admin role.
	agents := g.Group("/api/agents/:name")
	agents.POST("/tokens", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.createToken)
	agents.GET("/tokens", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin, rbac.AgentRoleWrite, rbac.AgentRoleRead), h.listTokens)
	agents.DELETE("/tokens/:id", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.revokeToken)
	agents.GET("/access-key", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.getAccessKey)
	agents.POST("/access-key/reveal", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.revealSecretKey)
	agents.POST("/access-key/reset", h.rbac.RequireAgentRole(rbac.AgentRoleAdmin), h.resetAccessKey)
}

// --- helpers -------------------------------------------------------------

// userID reads the authenticated user id from the gin context.
func (h *Handler) userID(c *gin.Context) string { return middleware.ParseUserID(c) }

// name returns the :name path param.
func (h *Handler) name(c *gin.Context) string { return c.Param("name") }

// resolveAgentID resolves :name → agent_id via the rbac store (the rbac
// middleware already enforced the role internally; we redo the resolution
// because the middleware does not expose agent_id — same pattern as the agent
// CRUD handler). Returns false (after responding) on not-found / ambiguous.
func (h *Handler) resolveAgentID(c *gin.Context) (string, bool) {
	res, err := h.rbacStore.ResolveAgent(c.Request.Context(), rbac.ResolveAgentParams{Name: h.name(c)})
	if err != nil {
		switch {
		case errors.Is(err, rbac.ErrNotFound):
			httperr.Respond(c, credentials.ErrAgentNotFound)
		case errors.Is(err, rbac.ErrAmbiguous):
			httperr.Respond(c, httperr.New(http.StatusBadRequest, "agent_name_ambiguous", "agent name matches multiple agents; specify a team"))
		default:
			httperr.Respond(c, err)
		}
		return "", false
	}
	return res.AgentID, true
}

// clientMeta extracts the operator ip + user agent for audit logs.
func clientMeta(c *gin.Context) (ip, ua string) {
	return c.ClientIP(), c.Request.UserAgent()
}

// --- Bearer Token CRUD ---------------------------------------------------

// createTokenRequest is the body for POST /api/agents/:name/tokens.
type createTokenRequest struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	ExpiresAt string   `json:"expires_at"` // ISO8601, optional
}

// tokenResponse is the one-time response carrying the plaintext token.
type tokenResponse struct {
	ID          string   `json:"id"`
	Token       string   `json:"token"`
	Name        string   `json:"name"`
	TokenPrefix string   `json:"token_prefix"`
	Scopes      []string `json:"scopes"`
	ExpiresAt   string   `json:"expires_at"`
	DisplayOnce bool     `json:"display_once"`
	Warning     string   `json:"warning"`
}

// createToken handles POST /api/agents/:name/tokens. Mints a bearer token,
// persists its hash + prefix, and returns the plaintext once with display_once.
func (h *Handler) createToken(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req createTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.ErrValidation.WithDetail("reason", "invalid json body"))
		return
	}
	if req.Name == "" {
		httperr.Respond(c, httperr.ErrValidation.WithDetail("reason", "name is required"))
		return
	}
	// parseExpiresAt validates + returns nil for an empty string (never expire).
	exp, err := parseExpiresAt(req.ExpiresAt)
	if err != nil {
		httperr.Respond(c, httperr.ErrValidation.WithDetail("reason", "expires_at must be ISO8601"))
		return
	}
	plaintext, row, err := h.store.CreateBearer(c.Request.Context(), credentials.CreateBearerParams{
		AgentID:   agentID,
		Name:      req.Name,
		Scopes:    req.Scopes,
		ExpiresAt: exp,
	})
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, tokenResponse{
		ID:          row.ID,
		Token:       plaintext,
		Name:        row.Name,
		TokenPrefix: row.TokenPrefix,
		Scopes:      scopesOrAll(row.Scopes),
		ExpiresAt:   formatTimePtr(row.ExpiresAt),
		DisplayOnce: true,
		Warning:     displayOnceWarning,
	})
}

// tokenListItem is the masked list view (no plaintext, no hash).
type tokenListItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TokenPrefix string   `json:"token_prefix"`
	Scopes      []string `json:"scopes"`
	CreatedAt   string   `json:"created_at"`
	LastUsedAt  string   `json:"last_used_at"`
	ExpiresAt   string   `json:"expires_at"`
	RevokedAt   string   `json:"revoked_at"`
}

// tokenListResponse wraps the bearer list + the aksk summary.
type tokenListResponse struct {
	Tokens    []tokenListItem   `json:"tokens"`
	AccessKey *accessKeySummary `json:"access_key"`
}

// accessKeySummary is the masked AK/SK view (no SK) returned alongside tokens.
type accessKeySummary struct {
	AccessKey string `json:"access_key"`
	HasSecret bool   `json:"has_secret"`
	CreatedAt string `json:"created_at"`
}

// listTokens handles GET /api/agents/:name/tokens. Returns masked bearer rows
// + the AK/SK summary (no SK, no hashes).
func (h *Handler) listTokens(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	bearers, aksk, err := h.store.ListTokens(c.Request.Context(), agentID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]tokenListItem, 0, len(bearers))
	for _, b := range bearers {
		items = append(items, tokenListItem{
			ID:          b.ID,
			Name:        b.Name,
			TokenPrefix: b.TokenPrefix,
			Scopes:      scopesOrAll(b.Scopes),
			CreatedAt:   formatTime(b.CreatedAt),
			LastUsedAt:  formatTimePtr(b.LastUsedAt),
			ExpiresAt:   formatTimePtr(b.ExpiresAt),
			RevokedAt:   formatTimePtr(b.RevokedAt),
		})
	}
	resp := tokenListResponse{Tokens: items}
	if aksk != nil {
		resp.AccessKey = &accessKeySummary{
			AccessKey: aksk.AccessKey,
			HasSecret: aksk.SecretKeyEncrypted != "",
			CreatedAt: formatTime(aksk.CreatedAt),
		}
	}
	respond(c, http.StatusOK, resp)
}

// revokeToken handles DELETE /api/agents/:name/tokens/:id. Soft-deletes the
// bearer token (revoked_at = NOW()) and writes an INFO audit log.
func (h *Handler) revokeToken(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	tokenID := c.Param("id")
	if err := h.store.RevokeToken(c.Request.Context(), agentID, tokenID); err != nil {
		if errors.Is(err, credentials.ErrTokenNotFound) {
			httperr.Respond(c, credentials.ErrTokenNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	ip, ua := clientMeta(c)
	h.logger.Info("token_revoked",
		"agent_id", agentID,
		"token_id", tokenID,
		"operator_user_id", h.userID(c),
		"ip", ip,
		"user_agent", ua,
	)
	respond(c, http.StatusNoContent, nil)
}
