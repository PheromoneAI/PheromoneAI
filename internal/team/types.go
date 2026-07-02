// Package team implements the Team management subdomain: Team CRUD, member
// management, onboarding, and the platform-admin cross-team view. It owns the
// request/response DTOs, validation, domain error codes, and the Store
// interface that the postgres layer implements (interface defined at the
// consumer, per project convention).
package team

import (
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Role constants mirror the team_members.role CHECK constraint
// ('owner' / 'admin' / 'member') defined in migration 0002.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// validRoles is the exhaustive set of acceptable member roles. AddMember /
// UpdateMemberRole validate against this so a stray body value can never reach
// the DB's CHECK constraint (which would surface as a 500).
var validRoles = map[string]bool{
	RoleOwner:  true,
	RoleAdmin:  true,
	RoleMember: true,
}

// IsValidRole reports whether r is one of the three team roles.
func IsValidRole(r string) bool { return validRoles[r] }

// Domain error codes. Each maps to a fixed HTTP status via httperr.New.
// Detail fields are attached per-call (e.g. agent_count on team_has_agents) so
// the frontend can render actionable messages.
var (
	ErrInvalidTeamName = httperr.New(400, "invalid_team_name", "team name is invalid")
	// Keep avatar validation in sync with internal/agent/types.go and internal/auth/handler.go.
	ErrInvalidAvatarURL   = httperr.New(400, "invalid_avatar_url", "avatar must be empty, an http(s) URL, or start with /api/uploads/")
	ErrInvalidRole        = httperr.New(400, "invalid_role", "role must be owner, admin, or member")
	ErrCannotGrantOwner   = httperr.New(403, "cannot_grant_owner", "only the platform admin can appoint an owner")
	ErrCannotRemoveOwner  = httperr.New(403, "cannot_remove_owner", "a team admin cannot remove an owner")
	ErrTeamNotFound       = httperr.New(404, "team_not_found", "team not found")
	ErrTargetUserNotFound = httperr.New(404, "target_user_not_found", "target user not found")
	ErrTeamHasAgents      = httperr.New(409, "team_has_agents", "team still has agents; remove or migrate them first")
	ErrMemberExists       = httperr.New(409, "member_exists", "user is already a team member")
	ErrTeamNameTaken      = httperr.New(409, "team_name_taken", "a team with this name already exists")
	ErrLastOwner          = httperr.New(409, "last_owner", "cannot remove or demote the last owner")
)

// NameMaxLen bounds team.name (matches the VARCHAR(128) column in 0002).
const NameMaxLen = 128

// AvatarMaxLen bounds team.avatar (matches VARCHAR(512)).
const AvatarMaxLen = 512

// ValidateName checks that a team name is 1..NameMaxLen runes and contains no
// Unicode control characters (spec: 名称与字段校验 / invalid_team_name). Empty,
// over-long, or control-char names all yield ErrInvalidTeamName.
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidTeamName
	}
	if len([]rune(name)) > NameMaxLen {
		return ErrInvalidTeamName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrInvalidTeamName
		}
	}
	return nil
}

// ValidateAvatar checks that an avatar is either empty (allowed), an http(s)
// URL, or a relative path beginning with /api/uploads/ (served by the avatar
// upload endpoint), all within the column length (spec: avatar 缺省允许 /
// invalid_avatar_url). Paths under /api/uploads/ must not contain ".." to
// reject traversal-encoded dirty data early.
func ValidateAvatar(avatar string) error {
	if avatar == "" {
		return nil
	}
	if len(avatar) > AvatarMaxLen {
		return ErrInvalidAvatarURL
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

// --- DTOs -----------------------------------------------------------------

// CreateTeamRequest is the body for POST /api/teams. description and avatar are
// optional; name is required and validated.
type CreateTeamRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Avatar      string `json:"avatar"`
}

// UpdateTeamRequest is the body for PATCH /api/teams/{tid}. All fields
// optional; only provided (non-pointer) values are applied. Because Go has no
// tri-state for strings, an empty string clears the field — teams.description
// / .avatar default to ” / NULL so clearing is safe and reversible.
type UpdateTeamRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Avatar      *string `json:"avatar"`
}

// AddMemberRequest is the body for POST /api/teams/{tid}/members. role must be
// a valid team role; 'owner' is rejected at the handler (only the platform
// admin appoint endpoint may set owner).
type AddMemberRequest struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}

// UpdateMemberRoleRequest is the body for PATCH /api/teams/{tid}/members/{uid}.
type UpdateMemberRoleRequest struct {
	Role string `json:"role"`
}

// AppointOwnerRequest is the body for POST /api/admin/teams/{tid}/owner.
type AppointOwnerRequest struct {
	UserID string `json:"user_id"`
}

// TeamResponse is the canonical Team representation returned by every team
// endpoint (spec: TeamResponse 字段约定). Counts are precomputed server-side so
// the frontend renders a card in one round-trip. role is the caller's role in
// the team; for the platform-admin cross-team view it is the virtual "admin".
type TeamResponse struct {
	TeamID      string    `json:"team_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Avatar      string    `json:"avatar"`
	MemberCount int64     `json:"member_count"`
	AgentCount  int64     `json:"agent_count"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TeamListResponse wraps a page of teams with a total for pagination.
type TeamListResponse struct {
	Items    []TeamResponse `json:"items"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

// MemberResponse is a single team member with their public profile.
type MemberResponse struct {
	UserID      string    `json:"user_id"`
	DisplayName string    `json:"display_name"`
	Avatar      string    `json:"avatar"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
}

// OnboardingResponse drives the post-login redirect: has_team=false → /onboarding,
// has_team=true → /teams. suggestion keeps the "what next" decision server-side.
type OnboardingResponse struct {
	HasTeam    bool   `json:"has_team"`
	TeamCount  int64  `json:"team_count"`
	Suggestion string `json:"suggestion"`
}

// AgentListResponse lived here as the Phase 5 placeholder shell; the real type
// is now in internal/agent (add-agent-crud-lifecycle) and the endpoint is owned
// by the agent handler.

// DefaultPageSize is the page size used when the caller omits page_size.
const DefaultPageSize = 20

// MaxPageSize caps page_size to bound query cost.
const MaxPageSize = 100
