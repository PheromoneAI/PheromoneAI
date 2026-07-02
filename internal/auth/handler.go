package auth

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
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
	ErrOIDCNotConfigured  = httperr.New(http.StatusInternalServerError, "oidc_not_configured", "GitHub OIDC is not configured")
	ErrStateMismatch      = httperr.New(http.StatusBadRequest, "state_mismatch", "OAuth state mismatch")
	ErrStateExpired       = httperr.New(http.StatusBadRequest, "state_expired", "OAuth state cookie missing or expired")
	ErrOAuthExchange      = httperr.New(http.StatusUnauthorized, "oauth_exchange_failed", "GitHub OAuth code exchange failed")
	ErrInvalidRequest     = httperr.New(http.StatusBadRequest, "invalid_request", "request body is missing required fields")
	ErrInvalidCredentials = httperr.New(http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
	// ErrInvalidAvatarURL is the 400 for an avatar value that is neither empty,
	// an http(s) URL, nor a /api/uploads/ relative path. Keep the message in sync
	// with internal/team/types.go and internal/agent/types.go ValidateAvatar.
	ErrInvalidAvatarURL = httperr.New(http.StatusBadRequest, "invalid_avatar_url", "avatar must be empty, an http(s) URL, or start with /api/uploads/")
	// ErrUserBanned is returned at login when the user is banned or soft-deleted.
	// Per spec it is a 403 (distinct from 401 invalid_credentials) so a banned
	// user knows they are denied rather than mistyping their password.
	ErrUserBanned = httperr.New(http.StatusForbidden, "user_banned", "user is banned or deleted")
	// httpErrUsernameTaken is the 409 response for a username clash. The store
	// returns the ErrUsernameTaken sentinel (defined in types.go); this factory
	// is the wire-level *httperr.Error the handler answers with.
	httpErrUsernameTaken = httperr.New(http.StatusConflict, "username_taken", "username is already taken")
)

// jwtTTL is the access-token lifetime minted after a successful login. Matches
// the GitHub OAuth callback path so both login routes yield identical tokens.
const jwtTTL = 24 * time.Hour

// bcryptCost matches migrations/0006_eval_and_channels.up.sql's bcrypt usage;
// cost 10 is the bcrypt default and provides adequate brute-force resistance.
const bcryptCost = 10

// Routes mounts the public auth endpoints onto g. The JWT-protected /me is
// registered separately via MeRoute so the caller controls which group carries
// the JWT middleware.
func (h *Handler) Routes(g *gin.RouterGroup) {
	g.GET("/api/auth/github/start", h.start)
	g.GET("/api/auth/callback", h.callback)
	g.POST("/api/auth/login", h.login)
	g.POST("/api/auth/logout", h.logout)
}

// MeRoute mounts the JWT-protected /api/auth/me onto a group that already has
// the JWT middleware applied.
func (h *Handler) MeRoute(g *gin.RouterGroup) {
	g.GET("/api/auth/me", h.me)
	g.PATCH("/api/auth/me", h.updateMe)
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
	// Banned / soft-deleted users cannot establish a session via OIDC either.
	// A brand-new user (CreatedNew) is never banned, so this only bars returning
	// users who were banned after their last login.
	if res.User.IsBannedOrDeleted() {
		h.clearStateCookie(c)
		httperr.Respond(c, ErrUserBanned)
		return
	}

	jwtSigned, err := h.signer.Sign(crypto.Claims{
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
		c.Redirect(http.StatusFound, appendToken(redirect, jwtSigned))
		return
	}
	q := u.Query()
	q.Set("token", jwtSigned)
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
	h.writeMeResponse(c, userID)
}

// writeMeResponse re-reads the user + identities and writes the /api/auth/me
// response body. Shared by GET me (200) and PATCH updateMe (200) so the two
// endpoints always return the same shape. GetUserByID failure → 401 (user
// vanished mid-session); ListIdentities failure → 500. The caller must have
// already verified userID is non-empty.
func (h *Handler) writeMeResponse(c *gin.Context, userID string) {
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
		"username":          user.Username,
		"identities":        identities,
	})
}

// logout is stateless: the client drops the JWT; the server returns 204.
func (h *Handler) logout(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

// loginRequest is the body for POST /api/auth/login.
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// login authenticates a user by username + password and mints a JWT. Per the
// spec, every failure mode (unknown user, no password set, wrong password) is
// collapsed to 401 invalid_credentials so a caller cannot enumerate usernames.
func (h *Handler) login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, ErrInvalidRequest)
		return
	}
	if req.Username == "" || req.Password == "" {
		httperr.Respond(c, ErrInvalidRequest)
		return
	}

	user, err := h.store.GetUserByUsername(c.Request.Context(), req.Username)
	if err != nil {
		// unknown username → unified 401 (do not distinguish from wrong password)
		httperr.Respond(c, ErrInvalidCredentials)
		return
	}
	// Banned / soft-deleted users cannot log in. This is a 403 (not 401) so the
	// denial is distinguishable from a wrong password — the user exists but is
	// explicitly barred. Checked after the user lookup so an unknown username
	// still returns 401 (no enumeration).
	if user.IsBannedOrDeleted() {
		httperr.Respond(c, ErrUserBanned)
		return
	}
	if user.PasswordHash == "" {
		// user exists but never set a password → still 401, same code
		httperr.Respond(c, ErrInvalidCredentials)
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		httperr.Respond(c, ErrInvalidCredentials)
		return
	}

	signed, err := h.signer.Sign(crypto.Claims{
		UserID: user.UserID,
		Type:   string(crypto.ClaimAccess),
	}, jwtTTL)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": signed})
}

// updateMeRequest is the partial-patch body for PATCH /api/auth/me. Each field
// is a pointer so JSON "field absent" (nil = leave untouched) is distinguished
// from "field present and empty" (non-nil empty string = clear it). Password
// arrives as plaintext and is bcrypt-hashed before storage. Avatar accepts an
// empty string (clear), an http(s) URL, or a /api/uploads/ relative path.
type updateMeRequest struct {
	Username    *string `json:"username"`
	Password    *string `json:"password"`
	DisplayName *string `json:"display_name"`
	Avatar      *string `json:"avatar"`
}

// updateMe partially updates the current user's username, password,
// display_name, and/or avatar. Setting a username already owned by another user
// returns 409 username_taken; an invalid avatar returns 400 invalid_avatar_url;
// the response mirrors me() and never exposes password_hash.
func (h *Handler) updateMe(c *gin.Context) {
	userID := userIDFromContext(c)
	if userID == "" {
		httperr.Respond(c, httperr.ErrUnauthorized)
		return
	}

	var req updateMeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		// An empty body (io.EOF) is a valid no-op patch: all fields stay nil and
		// we fall through. Any other decode error (malformed JSON, wrong types)
		// is a 400 invalid_request.
		if !errors.Is(err, io.EOF) {
			httperr.Respond(c, ErrInvalidRequest)
			return
		}
	}

	params := UpdateUserProfileParams{UserID: userID}
	if req.Username != nil {
		params.Username = req.Username
	}
	if req.Password != nil {
		hash, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcryptCost)
		if err != nil {
			httperr.Respond(c, httperr.ErrInternal)
			return
		}
		hashStr := string(hash)
		params.PasswordHash = &hashStr
	}
	if req.DisplayName != nil {
		params.DisplayName = req.DisplayName
	}
	if req.Avatar != nil {
		if err := validateAvatar(*req.Avatar); err != nil {
			httperr.Respond(c, err)
			return
		}
		params.Avatar = req.Avatar
	}

	if _, err := h.store.UpdateUserProfile(c.Request.Context(), params); err != nil {
		switch {
		case errors.Is(err, ErrUsernameTaken):
			httperr.Respond(c, httpErrUsernameTaken)
		case errors.Is(err, ErrUserNotFound):
			httperr.Respond(c, httperr.ErrUnauthorized)
		default:
			httperr.Respond(c, httperr.ErrInternal)
		}
		return
	}

	// Re-read the user so the response reflects the persisted state; reuse the
	// me() response shape.
	h.writeMeResponse(c, userID)
}

// validateAvatar accepts an empty string (clear), an http(s) URL, or a relative
// path beginning with /api/uploads/. Anything else is rejected. Paths under
// /api/uploads/ must not contain ".." to prevent traversal-encoded dirty data
// from landing in the DB (the GET :key route contains a "/" segment and would
// not route such a value to an object, but we reject early anyway).
// Keep avatar validation in sync with internal/team/types.go and internal/agent/types.go.
func validateAvatar(avatar string) error {
	if avatar == "" {
		return nil
	}
	if strings.HasPrefix(avatar, "/api/uploads/") {
		if strings.Contains(avatar, "..") {
			return ErrInvalidAvatarURL
		}
		return nil
	}
	u, err := url.Parse(avatar)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ErrInvalidAvatarURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrInvalidAvatarURL
	}
	return nil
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
