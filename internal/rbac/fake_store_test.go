package rbac

import (
	"context"
	"sync"
)

// fakeStore is an in-memory rbac.Store for unit-testing the middleware. It
// counts lookups so tests can assert cache hits.
type fakeStore struct {
	mu sync.Mutex

	teamRoles    map[string]string            // "team:user" → role; absence = not a member
	owners       map[string]bool              // "team:user" → owner
	agentRoles   map[string]string            // "agent:user" → role; absence = no role
	agentTeams   map[string]string            // agentID → teamID
	byNameInTeam map[string]string            // "team:name" → agentID
	byName       map[string][]AgentResolution // name → resolutions

	teamRoleLookups  int
	ownerLookups     int
	agentRoleLookups int
	agentTeamLookups int
	resolveLookups   int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		teamRoles:    map[string]string{},
		owners:       map[string]bool{},
		agentRoles:   map[string]string{},
		agentTeams:   map[string]string{},
		byNameInTeam: map[string]string{},
		byName:       map[string][]AgentResolution{},
	}
}

func (s *fakeStore) GetTeamMemberRole(_ context.Context, teamID, userID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.teamRoleLookups++
	role, ok := s.teamRoles[teamID+":"+userID]
	if !ok {
		return "", ErrNotFound
	}
	return role, nil
}

func (s *fakeStore) IsTeamOwner(_ context.Context, teamID, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownerLookups++
	return s.owners[teamID+":"+userID], nil
}

func (s *fakeStore) GetAgentMemberRole(_ context.Context, agentID, userID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agentRoleLookups++
	role, ok := s.agentRoles[agentID+":"+userID]
	if !ok {
		return "", ErrNotFound
	}
	return role, nil
}

func (s *fakeStore) GetAgentTeamID(_ context.Context, agentID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agentTeamLookups++
	team, ok := s.agentTeams[agentID]
	if !ok {
		return "", ErrNotFound
	}
	return team, nil
}

func (s *fakeStore) ResolveAgent(_ context.Context, p ResolveAgentParams) (AgentResolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveLookups++
	if p.AgentID != "" {
		team, ok := s.agentTeams[p.AgentID]
		if !ok {
			return AgentResolution{}, ErrNotFound
		}
		return AgentResolution{AgentID: p.AgentID, TeamID: team}, nil
	}
	if p.TeamID != "" {
		agentID, ok := s.byNameInTeam[p.TeamID+":"+p.Name]
		if !ok {
			return AgentResolution{}, ErrNotFound
		}
		return AgentResolution{AgentID: agentID, TeamID: p.TeamID}, nil
	}
	rows := s.byName[p.Name]
	switch len(rows) {
	case 0:
		return AgentResolution{}, ErrNotFound
	case 1:
		return rows[0], nil
	default:
		return AgentResolution{}, ErrAmbiguous
	}
}
