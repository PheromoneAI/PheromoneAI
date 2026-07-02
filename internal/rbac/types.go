// Package rbac implements pheromoneai's role-based access control middleware for
// the admin binary's JWT-protected routes. It enforces the two-layer model
// (Team role → Agent role) with a Team-Owner short-circuit and a platform-admin
// bypass, backed by a short-TTL LRU cache to keep the per-request DB cost low.
//
// RBAC is admin-only (ARCHITECTURE §3): gateway's external endpoints use
// Bearer/HMAC/Service-Token auth and are decoupled from this layer.
package rbac

import "context"

// TeamRole / AgentRole are the role strings stored in team_members /
// agent_members (CHECK-constrained by migration 0002). They are redeclared here
// so handlers and tests reference stable names rather than raw strings.
const (
	TeamRoleOwner  = "owner"
	TeamRoleAdmin  = "admin"
	TeamRoleMember = "member"

	AgentRoleAdmin = "admin"
	AgentRoleWrite = "write"
	AgentRoleRead  = "read"
)

// AgentResolution is the outcome of resolving an agent name (or id) to its
// (agent_id, team_id). The RBAC middleware uses it to then check Team/Agent
// roles.
type AgentResolution struct {
	AgentID string
	TeamID  string
}

// Store is the persistence interface the RBAC middleware depends on. It is
// defined here (the consumer) and implemented by internal/store/pg, per the
// project's "interface at the consumer" convention. Each lookup returns
// ErrNotFound when the row is absent so the middleware can distinguish "no
// membership" from a real DB error.
type Store interface {
	// GetTeamMemberRole returns the user's role in the team, or ErrNotFound.
	GetTeamMemberRole(ctx context.Context, teamID, userID string) (string, error)
	// IsTeamOwner reports whether the user owns the team.
	IsTeamOwner(ctx context.Context, teamID, userID string) (bool, error)
	// GetAgentMemberRole returns the user's role on the agent, or ErrNotFound.
	GetAgentMemberRole(ctx context.Context, agentID, userID string) (string, error)
	// GetAgentTeamID returns the team an agent belongs to, or ErrNotFound when
	// the agent does not exist.
	GetAgentTeamID(ctx context.Context, agentID string) (string, error)
	// ResolveAgent resolves an agent identified by name (within a team, when
	// teamID is set) or by id (when agentID is set). Exactly one of name/teamID
	// or agentID is used. Returns ErrNotFound when no agent matches and
	// ErrAmbiguous when a name without team context matches multiple agents.
	ResolveAgent(ctx context.Context, p ResolveAgentParams) (AgentResolution, error)
}

// ResolveAgentParams selects how ResolveAgent locates the agent. Set AgentID to
// resolve by id; set Name (+ optional TeamID) to resolve by name.
type ResolveAgentParams struct {
	AgentID string // when non-empty, resolve by id (TeamID ignored)
	Name    string // resolve by name
	TeamID  string // when set with Name, scope the name to this team
}

// errNotFound signals that a Store lookup matched no row.
type errNotFound struct{}

func (errNotFound) Error() string { return "rbac: not found" }

// ErrNotFound is returned by Store lookups when no row matches.
var ErrNotFound = errNotFound{}

// errAmbiguous signals that a name resolved to multiple agents.
type errAmbiguous struct{}

func (errAmbiguous) Error() string { return "rbac: ambiguous agent name" }

// ErrAmbiguous is returned by ResolveAgent when a name matches multiple agents
// and no team context was given.
var ErrAmbiguous = errAmbiguous{}
