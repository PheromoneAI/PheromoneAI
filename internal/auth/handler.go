package auth

import (
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// Handler wires the GitHub OIDC login endpoints onto a gin RouterGroup. It owns
// the state-cookie CSRF flow, the bind/create resolution, JWT minting, and the
// /me + /logout endpoints. /api/auth/me is JWT-protected; the rest are public.
type Handler struct {
	provider Provider
	binder   *Binder
	signer   *crypto.Signer
	store    UserRepository
	cfg      HandlerConfig
}

// HandlerConfig carries the cookie + redirect parameters from config.AuthConfig.
type HandlerConfig struct {
	StateCookieName      string
	StateTTL             time.Duration
	PostLoginRedirectURL string
	SecureCookie         bool // true in production (HTTPS)
}

// NewHandler builds a Handler. signer mints the post-login JWT.
func NewHandler(provider Provider, binder *Binder, signer *crypto.Signer, store UserRepository, cfg HandlerConfig) *Handler {
	if cfg.StateCookieName == "" {
		cfg.StateCookieName = "_oidc_state"
	}
	if cfg.StateTTL == 0 {
		cfg.StateTTL = 5 * time.Minute
	}
	if cfg.PostLoginRedirectURL == "" {
		cfg.PostLoginRedirectURL = "/auth/success"
	}
	return &Handler{
		provider: provider,
		binder:   binder,
		signer:   signer,
		store:    store,
		cfg:      cfg,
	}
}

// Auth-domain httperr factories. Codes match the spec delta exactly so clients
// can branch on them.
var (
	ErrOIDCNotConfigured = httperr.New(http.StatusInternalServerError, "oidc_not_configured", "GitHub OIDC is not configured")
	ErrStateMismatch     = httperr.New(http.StatusBadRequest, "state_mismatch", "OAuth state mismatch")
	ErrStateExpired      = httperr.New(http.StatusBadRequest, "state_expired", "OAuth state cookie missing or expired")
	ErrOAuthExchange     = httperr.New(http.StatusUnauthorized, "oauth_exchange_failed", "GitHub OAuth code exchange failed")
)

// Routes mounts the public auth endpoints onto g. The JWT-protected /me is
// registered separately via MeRoute so the caller controls which group carries
// the JWT middleware.
func (h *Handler) Routes(g *gin.RouterGroup) {
	g.GET("/api/auth/github/start", h.start)
	g.GET("/api/auth/callback", h.callback)
	g.POST("/api/auth/logout", h.logout)
}

// MeRoute mounts the JWT-protected /api/auth/me onto a group that already has
// the JWT middleware applied.
func (h *Handler) MeRoute(g *gin.RouterGroup) {
	g.GET("/api/auth/me", h.me)
}

// start generates a CSRF state, drops it in a short-lived cookie, and redirects
// to the provider's authorization URL.
func (h *Handler) start(c *gin.Context) {
	state, err := crypto.RandomURLSafe(32)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(h.cfg.StateCookieName, state, int(h.cfg.StateTTL.Seconds()), "/", "", h.cfg.SecureCookie, true)
	redirect := h.provider.AuthCodeURL(state)
	c.Redirect(http.StatusFound, redirect)
}

// callback verifies the state cookie, exchanges the code, fetches the user,
// binds/creates, mints a JWT, and redirects to the post-login URL with the
// token as a query param.
func (h *Handler) callback(c *gin.Context) {
	cookieState, err := c.Cookie(h.cfg.StateCookieName)
	if err != nil || cookieState == "" {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrStateExpired)
		return
	}
	queryState := c.Query("state")
	if queryState == "" || queryState != cookieState {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrStateMismatch)
		return
	}
	code := c.Query("code")
	if code == "" {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrOAuthExchange.WithDetail("reason", "missing code"))
		return
	}

	tok, err := h.provider.ExchangeCode(c.Request.Context(), code)
	if err != nil {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrOAuthExchange)
		return
	}
	remote, err := h.provider.FetchUserInfo(c.Request.Context(), tok)
	if err != nil {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrOAuthExchange)
		return
	}

	res, err := h.binder.BindOrCreate(c.Request.Context(), "github", remote)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}

	jwtTTL := 24 * time.Hour
	signed, err := h.signer.Sign(crypto.Claims{
		UserID: res.User.UserID,
		Type:   string(crypto.ClaimAccess),
	}, jwtTTL)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}

	h.clearStateCookie(c)
	redirect := h.cfg.PostLoginRedirectURL
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "" {
		// treat as absolute path; append token query
		c.Redirect(http.StatusFound, appendToken(redirect, signed))
		return
	}
	q := u.Query()
	q.Set("token", signed)
	u.RawQuery = q.Encode()
	c.Redirect(http.StatusFound, u.String())
}

// me returns the authenticated user's profile + bound identities.
func (h *Handler) me(c *gin.Context) {
	userID := userIDFromContext(c)
	if userID == "" {
		httperr.Respond(c, httperr.ErrUnauthorized)
		return
	}
	user, err := h.store.GetUserByID(c.Request.Context(), userID)
	if err != nil {
		httperr.Respond(c, httperr.ErrUnauthorized)
		return
	}
	identities, err := h.store.ListIdentities(c.Request.Context(), userID)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"user_id":           user.UserID,
		"display_name":      user.DisplayName,
		"avatar_url":        user.AvatarURL,
		"is_platform_admin": user.IsPlatformAdmin,
		"identities":        identities,
	})
}

// logout is stateless: the client drops the JWT; the server returns 204.
func (h *Handler) logout(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

func (h *Handler) clearStateCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(h.cfg.StateCookieName, "", -1, "/", "", h.cfg.SecureCookie, true)
}

// userIDFromContext reads the user id the JWT middleware stored. Imported here
// to avoid a circular dep on httpserver/middleware: the handler package and the
// middleware package both use the literal key string "user_id".
func userIDFromContext(c *gin.Context) string {
	v, ok := c.Get("user_id")
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// appendToken adds ?token=<jwt> to a redirect URL that may already carry a
// query string.
func appendToken(redirect, token string) string {
	sep := "?"
	if hasQuery(redirect) {
		sep = "&"
	}
	return redirect + sep + "token=" + url.QueryEscape(token)
}

func hasQuery(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '?' {
			return true
		}
	}
	return false
}
