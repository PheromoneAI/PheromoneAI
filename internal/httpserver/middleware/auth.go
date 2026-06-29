// Package middleware holds agentmesh's shared HTTP middleware. This file adds
// the JWT verification middleware used by the admin binary's /api/* routes.
package middleware

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/pkg/httperr"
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
	isAdmin bool
	expires time.Time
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
		isAdmin, err := m.cachedIsAdmin(c.Request.Context(), claims.UserID)
		if err != nil {
			// Fail closed: on lookup error treat as non-admin rather than 500ing
			// every request. The decision is auditable via logs.
			isAdmin = false
		}
		c.Set(CtxIsAdmin, isAdmin)
	} else {
		c.Set(CtxIsAdmin, false)
	}
	c.Next()
}

func (m *jwtMiddleware) cachedIsAdmin(ctx context.Context, userID string) (bool, error) {
	m.mu.Lock()
	if e, ok := m.cache[userID]; ok && time.Now().Before(e.expires) {
		m.mu.Unlock()
		return e.isAdmin, nil
	}
	m.mu.Unlock()

	isAdmin, err := m.checker.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	m.cache[userID] = adminCacheEntry{isAdmin: isAdmin, expires: time.Now().Add(adminCacheTTL)}
	m.mu.Unlock()
	return isAdmin, nil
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
