package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// RBACStore implements rbac.Store against team_members / agent_members / agents.
// It is the concrete implementation used by the admin binary's RBAC middleware.
type RBACStore struct {
	q *gen.Queries
}

// NewRBACStore builds an RBACStore against the given pool.
func NewRBACStore(pool *pgxpool.Pool) *RBACStore {
	return &RBACStore{q: gen.New(pool)}
}

// Compile-time check: *RBACStore satisfies rbac.Store.
var _ rbac.Store = (*RBACStore)(nil)

// GetTeamMemberRole returns the user's role in the team, or rbac.ErrNotFound.
func (s *RBACStore) GetTeamMemberRole(ctx context.Context, teamID, userID string) (string, error) {
	role, err := s.q.GetTeamMemberRole(ctx, gen.GetTeamMemberRoleParams{
		TeamID: teamID,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", rbac.ErrNotFound
		}
		return "", err
	}
	return role, nil
}

// IsTeamOwner reports whether the user owns the team.
func (s *RBACStore) IsTeamOwner(ctx context.Context, teamID, userID string) (bool, error) {
	return s.q.IsTeamOwner(ctx, gen.IsTeamOwnerParams{
		TeamID: teamID,
		UserID: userID,
	})
}

// GetAgentMemberRole returns the user's role on the agent, or rbac.ErrNotFound.
func (s *RBACStore) GetAgentMemberRole(ctx context.Context, agentID, userID string) (string, error) {
	role, err := s.q.GetAgentMemberRole(ctx, gen.GetAgentMemberRoleParams{
		AgentID: agentID,
		UserID:  userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", rbac.ErrNotFound
		}
		return "", err
	}
	return role, nil
}

// GetAgentTeamID returns the team an agent belongs to, or rbac.ErrNotFound.
func (s *RBACStore) GetAgentTeamID(ctx context.Context, agentID string) (string, error) {
	teamID, err := s.q.GetAgentTeamID(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", rbac.ErrNotFound
		}
		return "", err
	}
	return teamID, nil
}

// ResolveAgent resolves an agent by id or name (within a team). name without a
// team context returns rbac.ErrAmbiguous when multiple agents share the name.
func (s *RBACStore) ResolveAgent(ctx context.Context, p rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	if p.AgentID != "" {
		teamID, err := s.GetAgentTeamID(ctx, p.AgentID)
		if err != nil {
			return rbac.AgentResolution{}, err
		}
		return rbac.AgentResolution{AgentID: p.AgentID, TeamID: teamID}, nil
	}

	if p.TeamID != "" {
		agentID, err := s.q.ResolveAgentByNameInTeam(ctx, gen.ResolveAgentByNameInTeamParams{
			TeamID: p.TeamID,
			Name:   p.Name,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return rbac.AgentResolution{}, rbac.ErrNotFound
			}
			return rbac.AgentResolution{}, err
		}
		return rbac.AgentResolution{AgentID: agentID, TeamID: p.TeamID}, nil
	}

	// name without team context: may be ambiguous
	rows, err := s.q.ResolveAgentByName(ctx, p.Name)
	if err != nil {
		return rbac.AgentResolution{}, err
	}
	switch len(rows) {
	case 0:
		return rbac.AgentResolution{}, rbac.ErrNotFound
	case 1:
		return rbac.AgentResolution{AgentID: rows[0].AgentID, TeamID: rows[0].TeamID}, nil
	default:
		return rbac.AgentResolution{}, rbac.ErrAmbiguous
	}
}
