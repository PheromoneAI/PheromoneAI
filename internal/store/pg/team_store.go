package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
	"github.com/PheromoneAI/pheromoneai/internal/team"
)

// TeamStore implements team.Store against teams / team_members / agents / users.
// It is the concrete implementation used by the admin binary's team handlers.
//
// The Queries handle reads against the shared pool; CreateTeamWithOwner opens
// its own transaction so the team row and its owner membership commit atomically
// (design: 创建 Team 的事务边界).
type TeamStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
	// users backs UserExists via GetUserByID; the team subdomain must not assume
	// the caller wired a UserStore, so we hold an optional reference.
	users *UserStore
}

// NewTeamStore builds a TeamStore against the given pool. users may be nil; when
// non-nil it is used for UserExists, otherwise UserExists falls back to an
// inline count query via the pool.
func NewTeamStore(pool *pgxpool.Pool, users *UserStore) *TeamStore {
	return &TeamStore{pool: pool, q: gen.New(pool), users: users}
}

// Compile-time check: *TeamStore satisfies team.Store.
var _ team.Store = (*TeamStore)(nil)

// CreateTeamWithOwner inserts the team and the owner membership in one tx.
func (s *TeamStore) CreateTeamWithOwner(ctx context.Context, p team.CreateTeamParams) (team.TeamRow, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return team.TeamRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op on the commit path

	q := s.q.WithTx(tx)
	created, err := q.CreateTeam(ctx, gen.CreateTeamParams{
		TeamID:      p.TeamID,
		Name:        p.Name,
		Description: p.Description,
		Avatar:      ptrIfSet(p.Avatar),
		CreatedBy:   p.CreatedBy,
	})
	if err != nil {
		return team.TeamRow{}, err
	}
	if err := q.AddTeamMember(ctx, gen.AddTeamMemberParams{
		TeamID: p.TeamID,
		UserID: p.CreatedBy,
		Role:   team.RoleOwner,
	}); err != nil {
		return team.TeamRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return team.TeamRow{}, err
	}
	// The owner row was just written; counts are 1 member / 0 agents.
	return teamRowFromTeam(created, team.RoleOwner, 1, 0), nil
}

// GetTeam returns the active team by id.
func (s *TeamStore) GetTeam(ctx context.Context, teamID string) (team.TeamRow, error) {
	t, err := s.q.GetTeamByID(ctx, teamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return team.TeamRow{}, team.ErrTeamNotFound
		}
		return team.TeamRow{}, err
	}
	// Counts are advisory for the detail card; swallow transient count errors
	// rather than failing the whole read.
	return teamRowFromTeam(t, "", s.memberCount(ctx, teamID), s.countAgents(ctx, teamID)), nil
}

// GetTeamByName returns the active team by name, or ErrTeamNotFound.
// Used by createTeam to distinguish a name clash (409) from a team_id PK
// collision; counts are not needed (only existence matters).
func (s *TeamStore) GetTeamByName(ctx context.Context, name string) (team.TeamRow, error) {
	t, err := s.q.GetTeamByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return team.TeamRow{}, team.ErrTeamNotFound
		}
		return team.TeamRow{}, err
	}
	return teamRowFromTeam(t, "", 0, 0), nil
}

// memberCount returns the live member count; 0 on error (advisory field).
func (s *TeamStore) memberCount(ctx context.Context, teamID string) int64 {
	rows, err := s.q.ListTeamMembers(ctx, teamID)
	if err != nil {
		return 0
	}
	return int64(len(rows))
}

// ListTeamsByUser returns the user's teams with role + counts.
func (s *TeamStore) ListTeamsByUser(ctx context.Context, userID string) ([]team.TeamRow, error) {
	rows, err := s.q.ListTeamsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]team.TeamRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, team.TeamRow{
			TeamID:      r.TeamID,
			Name:        r.Name,
			Description: r.Description,
			Avatar:      valOrEmpty(r.Avatar),
			CreatedBy:   r.CreatedBy,
			CreatedAt:   r.CreatedAt.Time,
			UpdatedAt:   r.UpdatedAt.Time,
			Role:        r.Role,
			MemberCount: r.MemberCount,
			AgentCount:  r.AgentCount,
		})
	}
	return out, nil
}

// UpdateTeam patches an active team's name/description/avatar.
func (s *TeamStore) UpdateTeam(ctx context.Context, teamID, name, description, avatar string) (team.TeamRow, error) {
	t, err := s.q.UpdateTeam(ctx, gen.UpdateTeamParams{
		TeamID:      teamID,
		Name:        name,
		Description: description,
		Avatar:      ptrIfSet(avatar),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return team.TeamRow{}, team.ErrTeamNotFound
		}
		return team.TeamRow{}, err
	}
	return teamRowFromTeam(t, "", s.memberCount(ctx, teamID), s.countAgents(ctx, teamID)), nil
}

// SoftDelete tombstones the team.
func (s *TeamStore) SoftDelete(ctx context.Context, teamID string) error {
	return s.q.SoftDeleteTeam(ctx, teamID)
}

// CountAgentsByTeam returns active agent count under the team.
func (s *TeamStore) CountAgentsByTeam(ctx context.Context, teamID string) (int64, error) {
	return s.q.CountAgentsByTeam(ctx, teamID)
}

// ListAllTeams returns every active team (admin view).
func (s *TeamStore) ListAllTeams(ctx context.Context, limit, offset int) ([]team.TeamRow, error) {
	rows, err := s.q.ListAllTeamsForAdmin(ctx, gen.ListAllTeamsForAdminParams{
		Limit:  clampInt32(limit),
		Offset: clampInt32(offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]team.TeamRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, team.TeamRow{
			TeamID:      r.TeamID,
			Name:        r.Name,
			Description: r.Description,
			Avatar:      valOrEmpty(r.Avatar),
			CreatedBy:   r.CreatedBy,
			CreatedAt:   r.CreatedAt.Time,
			UpdatedAt:   r.UpdatedAt.Time,
			Role:        team.RoleAdmin, // virtual role for the platform-admin cross-team view
			MemberCount: r.MemberCount,
			AgentCount:  r.AgentCount,
		})
	}
	return out, nil
}

// ListAllTeamsWithDeleted is the include_deleted admin variant.
func (s *TeamStore) ListAllTeamsWithDeleted(ctx context.Context, limit, offset int) ([]team.TeamRow, error) {
	rows, err := s.q.ListAllTeamsForAdminWithDeleted(ctx, gen.ListAllTeamsForAdminWithDeletedParams{
		Limit:  clampInt32(limit),
		Offset: clampInt32(offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]team.TeamRow, 0, len(rows))
	for _, r := range rows {
		row := team.TeamRow{
			TeamID:      r.TeamID,
			Name:        r.Name,
			Description: r.Description,
			Avatar:      valOrEmpty(r.Avatar),
			CreatedBy:   r.CreatedBy,
			CreatedAt:   r.CreatedAt.Time,
			UpdatedAt:   r.UpdatedAt.Time,
			Role:        team.RoleAdmin,
			MemberCount: r.MemberCount,
			AgentCount:  r.AgentCount,
		}
		if r.DeletedAt.Valid {
			ts := r.DeletedAt.Time
			row.DeletedAt = &ts
		}
		out = append(out, row)
	}
	return out, nil
}

// CountAllTeams returns the active team total.
func (s *TeamStore) CountAllTeams(ctx context.Context) (int64, error) {
	return s.q.CountAllTeamsForAdmin(ctx)
}

// CountAllTeamsWithDeleted returns the team total incl. tombstones.
func (s *TeamStore) CountAllTeamsWithDeleted(ctx context.Context) (int64, error) {
	return s.q.CountAllTeamsForAdminWithDeleted(ctx)
}

// ListTeamMembers returns all members with public profiles.
func (s *TeamStore) ListTeamMembers(ctx context.Context, teamID string) ([]team.MemberProfile, error) {
	rows, err := s.q.ListTeamMembers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	out := make([]team.MemberProfile, 0, len(rows))
	for _, r := range rows {
		out = append(out, team.MemberProfile{
			UserID:      r.UserID,
			Role:        r.Role,
			JoinedAt:    r.JoinedAt.Time,
			DisplayName: valOrEmpty(r.DisplayName),
			Avatar:      valOrEmpty(r.AvatarUrl),
		})
	}
	return out, nil
}

// GetTeamMember returns a single membership, or team.ErrTeamNotFound.
func (s *TeamStore) GetTeamMember(ctx context.Context, teamID, userID string) (team.MemberProfile, error) {
	m, err := s.q.GetTeamMember(ctx, gen.GetTeamMemberParams{
		TeamID: teamID,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return team.MemberProfile{}, team.ErrTeamNotFound
		}
		return team.MemberProfile{}, err
	}
	return team.MemberProfile{
		UserID:   m.UserID,
		Role:     m.Role,
		JoinedAt: m.JoinedAt.Time,
	}, nil
}

// AddTeamMember inserts a membership row.
func (s *TeamStore) AddTeamMember(ctx context.Context, teamID, userID, role string) error {
	return s.q.AddTeamMember(ctx, gen.AddTeamMemberParams{
		TeamID: teamID,
		UserID: userID,
		Role:   role,
	})
}

// UpdateTeamMemberRole changes a member's role.
func (s *TeamStore) UpdateTeamMemberRole(ctx context.Context, teamID, userID, role string) error {
	return s.q.UpdateTeamMemberRole(ctx, gen.UpdateTeamMemberRoleParams{
		TeamID: teamID,
		UserID: userID,
		Role:   role,
	})
}

// RemoveTeamMember deletes a membership row.
func (s *TeamStore) RemoveTeamMember(ctx context.Context, teamID, userID string) error {
	return s.q.RemoveTeamMember(ctx, gen.RemoveTeamMemberParams{
		TeamID: teamID,
		UserID: userID,
	})
}

// CountTeamOwners returns the owner count.
func (s *TeamStore) CountTeamOwners(ctx context.Context, teamID string) (int64, error) {
	return s.q.CountTeamOwners(ctx, teamID)
}

// UpsertTeamOwner promotes a user to owner (insert if absent).
func (s *TeamStore) UpsertTeamOwner(ctx context.Context, teamID, userID string) error {
	return s.q.UpsertTeamMemberOwner(ctx, gen.UpsertTeamMemberOwnerParams{
		TeamID: teamID,
		UserID: userID,
	})
}

// CountTeamsByUser returns the user's active team count.
func (s *TeamStore) CountTeamsByUser(ctx context.Context, userID string) (int64, error) {
	return s.q.CountTeamsByUser(ctx, userID)
}

// UserExists reports whether a user_id is present. Uses the wired UserStore when
// available; otherwise falls back to a direct GetUserByID via the pool.
func (s *TeamStore) UserExists(ctx context.Context, userID string) (bool, error) {
	if s.users != nil {
		_, err := s.users.GetUserByID(ctx, userID)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, auth.ErrUserNotFound) {
			return false, nil
		}
		return false, err
	}
	_, err := s.q.GetUserByID(ctx, userID)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return false, err
}

// countAgents returns the active agent count; 0 on error (advisory field).
func (s *TeamStore) countAgents(ctx context.Context, teamID string) int64 {
	n, err := s.q.CountAgentsByTeam(ctx, teamID)
	if err != nil {
		return 0
	}
	return n
}

func teamRowFromTeam(t gen.Team, role string, memberCount, agentCount int64) team.TeamRow {
	return team.TeamRow{
		TeamID:      t.TeamID,
		Name:        t.Name,
		Description: t.Description,
		Avatar:      valOrEmpty(t.Avatar),
		CreatedBy:   t.CreatedBy,
		CreatedAt:   t.CreatedAt.Time,
		UpdatedAt:   t.UpdatedAt.Time,
		Role:        role,
		MemberCount: memberCount,
		AgentCount:  agentCount,
	}
}

// clampInt32 converts an int pagination value to int32 without overflow.
// limit/offset originate from the handler's parsePage (limit ≤ MaxPageSize=100,
// offset bounded by total), so the values are always small; the clamp is a
// defensive guard for direct callers.
func clampInt32(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 2147483647 {
		return 2147483647
	}
	return int32(n)
}
