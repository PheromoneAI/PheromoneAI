package team

import (
	"context"
	"time"
)

// MemberProfile is a team member row joined with the user's public profile.
// Used by ListTeamMembers.
type MemberProfile struct {
	UserID      string
	Role        string
	JoinedAt    time.Time
	DisplayName string // "" when the user has none set
	Avatar      string // "" when the user has none set
}

// TeamRow is a team with the caller's role and live counts, as produced by the
// list/detail queries. DeletedAt is populated only by the admin
// include_deleted view.
type TeamRow struct {
	TeamID      string
	Name        string
	Description string
	Avatar      string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	DeletedAt   *time.Time // nil unless include_deleted surfaced a tombstone
	Role        string     // caller's role in this team; "" when not a member (admin view)
	MemberCount int64
	AgentCount  int64
}

// CreateTeamParams carries the fields needed to insert a team and its owner
// membership in one transaction.
type CreateTeamParams struct {
	TeamID      string
	Name        string
	Description string
	Avatar      string // may be ""
	CreatedBy   string // user_id of the creator (becomes the owner)
}

// Store is the persistence interface for the team subdomain, defined here at
// the consumer and implemented by internal/store/pg. Methods that mutate
// membership are separate from reads so the handler can interleave guard
// checks (target user exists, last-owner protection) between lookups and writes.
type Store interface {
	// CreateTeamWithOwner inserts the team and the owner team_members row in a
	// single transaction. Either both persist or neither does.
	CreateTeamWithOwner(ctx context.Context, p CreateTeamParams) (TeamRow, error)

	// GetTeam returns the active team by id, or ErrTeamNotFound.
	GetTeam(ctx context.Context, teamID string) (TeamRow, error)

	// GetTeamByName returns the active team by name, or ErrTeamNotFound.
	// Used by createTeam to tell a name clash (409) from a team_id PK collision.
	GetTeamByName(ctx context.Context, name string) (TeamRow, error)

	// ListTeamsByUser returns the active teams the user belongs to, with their
	// role and counts.
	ListTeamsByUser(ctx context.Context, userID string) ([]TeamRow, error)

	// UpdateTeam patches name/description/avatar on an active team.
	UpdateTeam(ctx context.Context, teamID, name, description, avatar string) (TeamRow, error)

	// SoftDelete sets deleted_at=NOW() on the team. Callers guard with
	// CountAgentsByTeam first.
	SoftDelete(ctx context.Context, teamID string) error

	// CountAgentsByTeam returns the number of active agents under the team.
	CountAgentsByTeam(ctx context.Context, teamID string) (int64, error)

	// ListAllTeams returns every active team (admin cross-team view).
	ListAllTeams(ctx context.Context, limit, offset int) ([]TeamRow, error)
	// ListAllTeamsWithDeleted is the include_deleted variant.
	ListAllTeamsWithDeleted(ctx context.Context, limit, offset int) ([]TeamRow, error)
	// CountAllTeams returns the total active team count.
	CountAllTeams(ctx context.Context) (int64, error)
	// CountAllTeamsWithDeleted returns the total team count incl. tombstones.
	CountAllTeamsWithDeleted(ctx context.Context) (int64, error)

	// ListTeamMembers returns all members of a team with public profiles.
	ListTeamMembers(ctx context.Context, teamID string) ([]MemberProfile, error)
	// GetTeamMember returns the (team, user) membership, or ErrTeamNotFound when
	// the user is not a member.
	GetTeamMember(ctx context.Context, teamID, userID string) (MemberProfile, error)
	// AddTeamMember inserts a membership row. Caller pre-checks existence.
	AddTeamMember(ctx context.Context, teamID, userID, role string) error
	// UpdateTeamMemberRole changes a member's role.
	UpdateTeamMemberRole(ctx context.Context, teamID, userID, role string) error
	// RemoveTeamMember deletes a membership row.
	RemoveTeamMember(ctx context.Context, teamID, userID string) error
	// CountTeamOwners returns the number of owners on the team.
	CountTeamOwners(ctx context.Context, teamID string) (int64, error)

	// UpsertTeamOwner promotes a user to owner (insert if absent), used by the
	// platform admin appoint endpoint.
	UpsertTeamOwner(ctx context.Context, teamID, userID string) error

	// CountTeamsByUser returns the number of active teams the user belongs to
	// (drives onboarding).
	CountTeamsByUser(ctx context.Context, userID string) (int64, error)

	// UserExists reports whether a user_id is present in users. Used to validate
	// the target of an add-member / appoint-owner before writing.
	UserExists(ctx context.Context, userID string) (bool, error)
}
