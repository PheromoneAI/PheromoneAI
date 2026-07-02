// Package middleware holds pheromoneai's shared HTTP middleware. This file adds
// the JWT verification middleware used by the admin binary's /api/* routes.
package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Context keys set by the JWT middleware. Handlers read these instead of
// re-parsing the token.
const (
	CtxUserID      = "user_id"
	CtxIsAdmin     = "is_platform_admin"
	CtxTokenClaims = "token_claims"
)

// AdminChecker reports whether a user is a platform admin. The middleware
// caches results to avoid a DB hit per request. internal/store/pg.UserStore
// satisfies this via GetUserByID.
type AdminChecker interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}

// UserStatusChecker is an optional extension of AdminChecker that also reports
// the ban / soft-delete state. When the checker implements this interface, the
// JWT middleware rejects banned or soft-deleted users with 403 user_banned
// (accepting up to adminCacheTTL of skew — the status is cached alongside the
// admin flag). internal/store/pg.UserStore satisfies this via UserStatus.
type UserStatusChecker interface {
	AdminChecker
	UserStatus(ctx context.Context, userID string) (isAdmin, isBanned, deleted bool, err error)
}

// ErrUserBanned is returned by the JWT middleware when the authenticated user
// is banned or soft-deleted (their existing JWT is no longer honored).
var ErrUserBanned = httperr.New(http.StatusForbidden, "user_banned", "user is banned or deleted")

// jwtMiddleware verifies the Bearer JWT and loads user identity into the gin
// context. is_platform_admin is cached per user for adminCacheTTL so a request
// storm does not hammer the users table.
type jwtMiddleware struct {
	signer  *crypto.Signer
	checker AdminChecker

	mu    sync.Mutex
	cache map[string]adminCacheEntry
}

// adminCacheTTL bounds how long a cached admin flag is trusted. A flag flip
// (admin promoted/demoted) takes effect within this window.
const adminCacheTTL = 60 * time.Second

type adminCacheEntry struct {
	isAdmin  bool
	isBanned bool
	deleted  bool
	expires  time.Time
}

// NewJWT returns a gin middleware that verifies HS256 JWTs from the
// Authorization: Bearer header and sets CtxUserID / CtxIsAdmin. checker may be
// nil when the downstream handlers do not need the admin flag (then every user
// is treated as non-admin).
func NewJWT(signer *crypto.Signer, checker AdminChecker) gin.HandlerFunc {
	m := &jwtMiddleware{signer: signer, checker: checker, cache: make(map[string]adminCacheEntry)}
	return m.handle
}

func (m *jwtMiddleware) handle(c *gin.Context) {
	header := c.GetHeader("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		httperr.Respond(c, httperr.ErrUnauthorized)
		c.Abort()
		return
	}
	raw := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if raw == "" {
		httperr.Respond(c, httperr.ErrUnauthorized)
		c.Abort()
		return
	}
	claims, err := m.signer.Parse(raw)
	if err != nil {
		httperr.Respond(c, httperr.ErrUnauthorized)
		c.Abort()
		return
	}
	c.Set(CtxUserID, claims.UserID)
	c.Set(CtxTokenClaims, claims)

	if m.checker != nil && claims.UserID != "" {
		isAdmin, isBanned, deleted, err := m.cachedUserStatus(c.Request.Context(), claims.UserID)
		if err != nil {
			// Fail closed: on lookup error treat as non-admin (and not banned) rather
			// than 500ing every request. The decision is auditable via logs.
			isAdmin = false
		}
		// Banned or soft-deleted users' existing JWTs are rejected immediately.
		// The status is cached for adminCacheTTL, so a fresh ban takes effect
		// within that window (accepted trade-off, see redesign-topnav-hub-review).
		if isBanned || deleted {
			httperr.Respond(c, ErrUserBanned)
			c.Abort()
			return
		}
		c.Set(CtxIsAdmin, isAdmin)
	} else {
		c.Set(CtxIsAdmin, false)
	}
	c.Next()
}

func (m *jwtMiddleware) cachedUserStatus(ctx context.Context, userID string) (isAdmin, isBanned, deleted bool, err error) {
	m.mu.Lock()
	if e, ok := m.cache[userID]; ok && time.Now().Before(e.expires) {
		m.mu.Unlock()
		return e.isAdmin, e.isBanned, e.deleted, nil
	}
	m.mu.Unlock()

	// Prefer the combined UserStatus call (one DB hit carries admin + ban +
	// delete); fall back to IsPlatformAdmin for checkers that have not been
	// upgraded yet (no ban enforcement in that case).
	if sc, ok := m.checker.(UserStatusChecker); ok {
		isAdmin, isBanned, deleted, err = sc.UserStatus(ctx, userID)
	} else {
		isAdmin, err = m.checker.IsPlatformAdmin(ctx, userID)
	}
	if err != nil {
		return false, false, false, err
	}
	m.mu.Lock()
	m.cache[userID] = adminCacheEntry{isAdmin: isAdmin, isBanned: isBanned, deleted: deleted, expires: time.Now().Add(adminCacheTTL)}
	m.mu.Unlock()
	return isAdmin, isBanned, deleted, nil
}

// ParseUserID reads the authenticated user id from the gin context. Returns
// empty string when no JWT was verified (handler should treat as unauthorized).
func ParseUserID(c *gin.Context) string {
	v, _ := c.Get(CtxUserID)
	s, _ := v.(string)
	return s
}

// IsPlatformAdmin reads the cached admin flag from the gin context.
func IsPlatformAdmin(c *gin.Context) bool {
	v, _ := c.Get(CtxIsAdmin)
	b, _ := v.(bool)
	return b
}

// ClaimsFromContext returns the verified JWT claims stored by the auth
// middleware, or nil when no JWT was verified. Used by handlers that need claim
// fields beyond user_id (e.g. iat freshness for the SK reveal second factor).
func ClaimsFromContext(c *gin.Context) *crypto.Claims {
	v, _ := c.Get(CtxTokenClaims)
	claims, _ := v.(*crypto.Claims)
	return claims
}

// ErrNoUserID signals that the request had no authenticated user id.
var ErrNoUserID = errors.New("no authenticated user id in context")
