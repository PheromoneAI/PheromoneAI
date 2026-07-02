package rbac

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// CacheTTL bounds how long a cached RBAC lookup is trusted. A role change
// (member added/removed/promoted) takes effect within this window even if a
// handler forgets to call Invalidate.
const CacheTTL = 30 * time.Second

// cacheSize caps the LRU. 1024 covers the hot (team/agent, user) set for a
// medium deployment; evicted entries simply re-query the DB.
const cacheSize = 1024

// httperr factories for RBAC denials. Bodies carry only the code + a generic
// message — never the user's current role or the required role list, so an
// attacker cannot infer the permission structure from a 403 (design.md
// "错误信息脱敏").
var (
	ErrTeamRoleDenied     = httperr.New(http.StatusForbidden, "team_role_denied", "Permission denied")
	ErrAgentRoleDenied    = httperr.New(http.StatusForbidden, "agent_role_denied", "Permission denied")
	ErrPlatformAdminReq   = httperr.New(http.StatusForbidden, "platform_admin_required", "Permission denied")
	ErrMissingTeamID      = httperr.New(http.StatusBadRequest, "missing_team_id", "team_id is required")
	ErrMissingAgentRef    = httperr.New(http.StatusBadRequest, "missing_agent_ref", "agent name or id is required")
	ErrAgentNotFound      = httperr.New(http.StatusNotFound, "agent_not_found", "agent not found")
	ErrAgentNameAmbiguous = httperr.New(http.StatusBadRequest, "agent_name_ambiguous", "agent name matches multiple agents; specify a team")
)

// cacheEntry holds a cached lookup result and its expiry. The value is typed
// as any since the cache stores roles (string), owner flags (bool), and
// resolutions (AgentResolution) under distinct key prefixes.
type cacheEntry struct {
	value   any
	expires time.Time
}

// RBAC is the role-based access control middleware factory. Construct once per
// process (admin) and reuse across route groups; the cache is shared so a user
// hitting several protected endpoints in quick succession pays one DB round-trip
// per lookup type.
type RBAC struct {
	store Store
	cache *lru.Cache[string, cacheEntry]
}

// New builds an RBAC with a fresh LRU cache. store is the pg.RBACStore in prod
// or a fake in tests.
func New(store Store) *RBAC {
	c, _ := lru.New[string, cacheEntry](cacheSize)
	return &RBAC{store: store, cache: c}
}

// --- context helpers -------------------------------------------------------

// These mirror internal/httpserver/middleware.CtxUserID / CtxIsAdmin. Redeclared
// here so rbac does not import httpserver/middleware (which imports crypto);
// the literal key strings are the contract between the two packages.
const (
	ctxUserIDKey  = "user_id"
	ctxIsAdminKey = "is_platform_admin"
)

func userID(c *gin.Context) string {
	v, _ := c.Get(ctxUserIDKey)
	s, _ := v.(string)
	return s
}

func isPlatformAdmin(c *gin.Context) bool {
	v, _ := c.Get(ctxIsAdminKey)
	b, _ := v.(bool)
	return b
}

// --- cache helpers ---------------------------------------------------------

func (r *RBAC) cached(key string) (any, bool) {
	e, ok := r.cache.Get(key)
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		r.cache.Remove(key)
		return nil, false
	}
	return e.value, true
}

func (r *RBAC) set(key string, value any) {
	r.cache.Add(key, cacheEntry{value: value, expires: time.Now().Add(CacheTTL)})
}

// InvalidateTeam clears the cached Team role / owner lookups for one (team, user).
// Call after team_members changes for that pair.
func (r *RBAC) InvalidateTeam(teamID, userID string) {
	r.cache.Remove(fmt.Sprintf("role:%s:%s", teamID, userID))
	r.cache.Remove(fmt.Sprintf("owner:%s:%s", teamID, userID))
}

// InvalidateAgent clears the cached agent role + team lookup for one agent/user.
// Call after agent_members changes or an agent moves teams (rare).
func (r *RBAC) InvalidateAgent(agentID, userID string) {
	r.cache.Remove(fmt.Sprintf("arole:%s:%s", agentID, userID))
	r.cache.Remove(fmt.Sprintf("ateam:%s", agentID))
}

// InvalidateAll clears the whole cache. Call after a bulk admin-flag change.
func (r *RBAC) InvalidateAll() {
	r.cache.Purge()
}

// --- RequirePlatformAdmin --------------------------------------------------

// RequirePlatformAdmin allows only users whose JWT context carries
// is_platform_admin=true. No DB lookup (the flag was loaded by the JWT
// middleware and is already cached there).
func (r *RBAC) RequirePlatformAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isPlatformAdmin(c) {
			c.Next()
			return
		}
		httperr.Respond(c, ErrPlatformAdminReq)
		c.Abort()
	}
}

// --- RequireTeamRole -------------------------------------------------------

// teamIDParam is the set of path param names tried to find a team id.
var teamIDParam = []string{"team_id", "tid"}

func teamIDFromContext(c *gin.Context) string {
	for _, p := range teamIDParam {
		if v := c.Param(p); v != "" {
			return v
		}
	}
	return ""
}

// RequireTeamRole returns a middleware that admits users whose role in the
// team (from the URL's team_id/tid param) is one of roles, or who is a platform
// admin. Membership absence and role mismatch both yield team_role_denied.
func (r *RBAC) RequireTeamRole(roles ...string) gin.HandlerFunc {
	allowed := roleSet(roles)
	return func(c *gin.Context) {
		if isPlatformAdmin(c) {
			c.Next()
			return
		}
		tid := teamIDFromContext(c)
		if tid == "" {
			httperr.Respond(c, ErrMissingTeamID)
			c.Abort()
			return
		}
		uid := userID(c)
		role, err := r.teamRole(c.Request.Context(), tid, uid)
		if err != nil {
			httperr.Respond(c, ErrTeamRoleDenied)
			c.Abort()
			return
		}
		if !allowed[role] {
			httperr.Respond(c, ErrTeamRoleDenied)
			c.Abort()
			return
		}
		c.Next()
	}
}

func (r *RBAC) teamRole(ctx context.Context, teamID, userID string) (string, error) {
	key := fmt.Sprintf("role:%s:%s", teamID, userID)
	if v, ok := r.cached(key); ok {
		return v.(string), nil
	}
	role, err := r.store.GetTeamMemberRole(ctx, teamID, userID)
	if err != nil {
		// ErrNotFound (not a member) and real DB errors both surface to the
		// caller as a denial; the middleware fail-closes on either.
		return "", err
	}
	r.set(key, role)
	return role, nil
}

// --- RequireAgentRole ------------------------------------------------------

// agentRefParam is the set of path param names tried to find an agent id/name.
var agentRefParam = []string{"agent_id", "agent_name", "name"}

func agentRefFromContext(c *gin.Context) (ref, team string) {
	for _, p := range agentRefParam {
		if v := c.Param(p); v != "" {
			ref = v
			break
		}
	}
	team = teamIDFromContext(c)
	return ref, team
}

// RequireAgentRole returns a middleware that admits users who are platform
// admins, who own the agent's team, or whose agent_members role is one of roles.
// The agent is resolved from the URL's agent_id/agent_name/name param (scoped
// to the team when the URL carries team_id/tid).
func (r *RBAC) RequireAgentRole(roles ...string) gin.HandlerFunc {
	allowed := roleSet(roles)
	return func(c *gin.Context) {
		if isPlatformAdmin(c) {
			c.Next()
			return
		}
		ref, team := agentRefFromContext(c)
		if ref == "" {
			httperr.Respond(c, ErrMissingAgentRef)
			c.Abort()
			return
		}
		uid := userID(c)

		res, err := r.resolveAgent(c.Request.Context(), ref, team)
		if err != nil {
			respondAgentResolveError(c, err)
			c.Abort()
			return
		}

		// Team Owner short-circuit: owners bypass agent-level RBAC.
		owner, err := r.isOwner(c.Request.Context(), res.TeamID, uid)
		if err == nil && owner {
			c.Next()
			return
		}

		role, err := r.agentRole(c.Request.Context(), res.AgentID, uid)
		if err != nil {
			httperr.Respond(c, ErrAgentRoleDenied)
			c.Abort()
			return
		}
		if !allowed[role] {
			httperr.Respond(c, ErrAgentRoleDenied)
			c.Abort()
			return
		}
		c.Next()
	}
}

// resolveAgent resolves a ref (id or name) to (agent_id, team_id), caching the
// result. A ref starting with "agent_" is treated as an id; otherwise as a
// name. When team is empty and the ref is a name, the store may return
// ErrAmbiguous.
func (r *RBAC) resolveAgent(ctx context.Context, ref, team string) (AgentResolution, error) {
	p := ResolveAgentParams{}
	if isAgentID(ref) {
		p.AgentID = ref
	} else {
		p.Name = ref
		p.TeamID = team
	}
	key := fmt.Sprintf("resolve:%s:%s", team, ref)
	if v, ok := r.cached(key); ok {
		return v.(AgentResolution), nil
	}
	res, err := r.store.ResolveAgent(ctx, p)
	if err != nil {
		return AgentResolution{}, err
	}
	r.set(key, res)
	return res, nil
}

func (r *RBAC) isOwner(ctx context.Context, teamID, userID string) (bool, error) {
	key := fmt.Sprintf("owner:%s:%s", teamID, userID)
	if v, ok := r.cached(key); ok {
		return v.(bool), nil
	}
	owner, err := r.store.IsTeamOwner(ctx, teamID, userID)
	if err != nil {
		return false, err
	}
	r.set(key, owner)
	return owner, nil
}

func (r *RBAC) agentRole(ctx context.Context, agentID, userID string) (string, error) {
	key := fmt.Sprintf("arole:%s:%s", agentID, userID)
	if v, ok := r.cached(key); ok {
		return v.(string), nil
	}
	role, err := r.store.GetAgentMemberRole(ctx, agentID, userID)
	if err != nil {
		return "", err
	}
	r.set(key, role)
	return role, nil
}

// respondAgentResolveError maps a ResolveAgent error to the right httperr.
func respondAgentResolveError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httperr.Respond(c, ErrAgentNotFound)
	case errors.Is(err, ErrAmbiguous):
		httperr.Respond(c, ErrAgentNameAmbiguous)
	default:
		httperr.Respond(c, ErrAgentNotFound)
	}
}

// isAgentID reports whether ref looks like an agent id (prefix "agent_"). Names
// are free-form display strings and never carry this prefix.
func isAgentID(ref string) bool {
	return len(ref) > len("agent_") && ref[:len("agent_")] == "agent_"
}

func roleSet(roles []string) map[string]bool {
	m := make(map[string]bool, len(roles))
	for _, r := range roles {
		m[r] = true
	}
	return m
}
