package handler

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
)

// fakeAgentStore is an in-memory agent.Store for handler unit tests.
type fakeAgentStore struct {
	mu           sync.Mutex
	agents       map[string]agent.AgentRow // by agent_id
	byTeamName   map[string]string         // "teamID:name" → agent_id
	skills       map[string][]string       // agent_id → skill_ids
	mcps         map[string][]string       // agent_id → mcp_server_ids
	members      map[string]string         // "agentID:userID" → role
	teamMembers  map[string]string         // "teamID:userID" → team role (for RequireTeamRole)
	skillByName  map[string]string         // skill name → id
	mcpByName    map[string]string         // mcp name → id
	modelByKey   map[string]string         // "teamID:provider:modelName" → model id
	modelExists  map[string]bool           // "teamID:modelID" → enabled
	createdAdmin []string                  // agent_ids that got an admin member on create
}

func newFakeAgentStore() *fakeAgentStore {
	return &fakeAgentStore{
		agents:      map[string]agent.AgentRow{},
		byTeamName:  map[string]string{},
		skills:      map[string][]string{},
		mcps:        map[string][]string{},
		members:     map[string]string{},
		teamMembers: map[string]string{},
		skillByName: map[string]string{},
		mcpByName:   map[string]string{},
		modelByKey:  map[string]string{},
		modelExists: map[string]bool{},
	}
}

func (s *fakeAgentStore) CreateAgentWithAdmin(ctx context.Context, p agent.CreateAgentParams) (agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := p.TeamID + ":" + p.Name
	if _, ok := s.byTeamName[key]; ok {
		return agent.AgentRow{}, agent.ErrAgentNameTaken
	}
	row := agent.AgentRow{
		AgentID: p.AgentID, Name: p.Name, Description: p.Description, Soul: p.Soul,
		Avatar: p.Avatar, ModelName: p.ModelName, ToolGroups: p.ToolGroups, ToolGroupsAll: p.ToolGroupsAll,
		ThinkingEnabled: p.ThinkingEnabled, ReasoningEffort: p.ReasoningEffort, Status: p.Status,
		TeamID: p.TeamID, Visibility: p.Visibility, SubagentEnabled: p.SubagentEnabled,
		MaxConcurrentSubagents: p.MaxConcurrentSubagents, ExtraConfig: p.ExtraConfig, CreatedBy: p.CreatedBy,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	s.agents[p.AgentID] = row
	s.byTeamName[key] = p.AgentID
	s.members[p.AgentID+":"+p.CreatedBy] = "admin"
	s.createdAdmin = append(s.createdAdmin, p.AgentID)
	return row, nil
}

func (s *fakeAgentStore) GetAgentByTeamAndName(ctx context.Context, teamID, name string) (agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byTeamName[teamID+":"+name]
	if !ok {
		return agent.AgentRow{}, agent.ErrAgentNotFound
	}
	return s.agents[id], nil
}

func (s *fakeAgentStore) GetAgentByID(ctx context.Context, agentID string) (agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.agents[agentID]
	if !ok {
		return agent.AgentRow{}, agent.ErrAgentNotFound
	}
	return row, nil
}

func (s *fakeAgentStore) ListAgentsByTeam(ctx context.Context, f agent.ListFilter) ([]agent.AgentRow, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agent.AgentRow
	for _, r := range s.agents {
		if r.TeamID != f.TeamID || r.DeletedAt != nil {
			continue
		}
		if f.Status != "" && r.Status != f.Status {
			continue
		}
		out = append(out, r)
	}
	return out, int64(len(out)), nil
}

func (s *fakeAgentStore) ListPublicAgents(ctx context.Context, teamIDFilter string, pageSize, offset int) ([]agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agent.AgentRow
	for _, r := range s.agents {
		if r.DeletedAt != nil || r.Status != agent.StatusPublished || r.Visibility != agent.VisibilityPublic {
			continue
		}
		if teamIDFilter != "" && r.TeamID != teamIDFilter {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *fakeAgentStore) UpdateAgent(ctx context.Context, agentID string, p agent.UpdateAgentParams) (agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.agents[agentID]
	if !ok {
		return agent.AgentRow{}, agent.ErrAgentNotFound
	}
	if p.Name != nil {
		// enforce uniqueness on rename
		if existing, ok := s.byTeamName[row.TeamID+":"+*p.Name]; ok && existing != agentID {
			return agent.AgentRow{}, agent.ErrAgentNameTaken
		}
		delete(s.byTeamName, row.TeamID+":"+row.Name)
		row.Name = *p.Name
		s.byTeamName[row.TeamID+":"+row.Name] = agentID
	}
	if p.Description != nil {
		row.Description = *p.Description
	}
	if p.Soul != nil {
		row.Soul = *p.Soul
	}
	if p.Avatar != nil {
		row.Avatar = *p.Avatar
	}
	if p.ModelName != nil {
		row.ModelName = *p.ModelName
	}
	if p.ToolGroupsSet {
		row.ToolGroups = p.ToolGroups
		row.ToolGroupsAll = p.ToolGroupsAll
	}
	if p.ThinkingEnabled != nil {
		row.ThinkingEnabled = *p.ThinkingEnabled
	}
	if p.ReasoningEffort != nil {
		row.ReasoningEffort = *p.ReasoningEffort
	}
	if p.Visibility != nil {
		row.Visibility = *p.Visibility
	}
	if p.SubagentEnabled != nil {
		row.SubagentEnabled = *p.SubagentEnabled
	}
	if p.MaxConcurrentSubagents != nil {
		row.MaxConcurrentSubagents = int32(*p.MaxConcurrentSubagents)
	}
	if p.ExtraConfig != nil {
		row.ExtraConfig = *p.ExtraConfig
	}
	row.UpdatedAt = time.Now()
	s.agents[agentID] = row
	return row, nil
}

func (s *fakeAgentStore) UpdateStatus(ctx context.Context, agentID, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.agents[agentID]
	if !ok {
		return agent.ErrAgentNotFound
	}
	row.Status = status
	row.UpdatedAt = time.Now()
	s.agents[agentID] = row
	return nil
}

// UpdateStatusTx mirrors UpdateStatus; the fake has no real tx isolation, so
// the tx arg is ignored (the in-memory map is the single source of truth).
func (s *fakeAgentStore) UpdateStatusTx(ctx context.Context, _ pgx.Tx, agentID, status string) error {
	return s.UpdateStatus(ctx, agentID, status)
}

// RunInTx runs fn immediately; the fake has no real transaction, so fn receives
// a nil tx (the hook's noop ignores it). A non-nil error propagates.
func (s *fakeAgentStore) RunInTx(_ context.Context, fn func(tx pgx.Tx) error) error {
	return fn(nil)
}

func (s *fakeAgentStore) SoftDelete(ctx context.Context, agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.agents[agentID]
	if !ok {
		return agent.ErrAgentNotFound
	}
	now := time.Now()
	row.DeletedAt = &now
	s.agents[agentID] = row
	delete(s.byTeamName, row.TeamID+":"+row.Name)
	return nil
}

func (s *fakeAgentStore) Duplicate(ctx context.Context, p agent.DuplicateParams) (agent.AgentRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, ok := s.agents[p.SourceAgentID]
	if !ok {
		return agent.AgentRow{}, agent.ErrAgentNotFound
	}
	if _, ok := s.byTeamName[src.TeamID+":"+p.NewName]; ok {
		return agent.AgentRow{}, agent.ErrAgentNameTaken
	}
	dup := src
	dup.AgentID = p.NewAgentID
	dup.Name = p.NewName
	dup.Status = agent.StatusDraft
	dup.Visibility = agent.VisibilityPrivate
	dup.CreatedBy = p.OperatorID
	dup.CreatedAt = time.Now()
	dup.UpdatedAt = time.Now()
	s.agents[p.NewAgentID] = dup
	s.byTeamName[src.TeamID+":"+p.NewName] = p.NewAgentID
	s.members[p.NewAgentID+":"+p.OperatorID] = "admin"
	s.skills[p.NewAgentID] = append([]string{}, s.skills[p.SourceAgentID]...)
	s.mcps[p.NewAgentID] = append([]string{}, s.mcps[p.SourceAgentID]...)
	return dup, nil
}

func (s *fakeAgentStore) BuildExport(ctx context.Context, agentID string) (agent.AgentExportData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.agents[agentID]
	if !ok {
		return agent.AgentExportData{}, agent.ErrAgentNotFound
	}
	skills := make([]agent.SkillRef, 0, len(s.skills[agentID]))
	for _, id := range s.skills[agentID] {
		skills = append(skills, agent.SkillRef{Name: id})
	}
	mcps := make([]agent.MCPRef, 0, len(s.mcps[agentID]))
	for _, id := range s.mcps[agentID] {
		mcps = append(mcps, agent.MCPRef{Name: id})
	}
	return agent.AgentExportData{
		Name: row.Name, Soul: row.Soul, ToolGroups: row.ToolGroups, ToolGroupsAll: row.ToolGroupsAll,
		Skills: skills, MCPServers: mcps, ThinkingEnabled: row.ThinkingEnabled,
		ReasoningEffort: row.ReasoningEffort, SubagentEnabled: row.SubagentEnabled,
		MaxConcurrentSubagents: row.MaxConcurrentSubagents, ExtraConfig: row.ExtraConfig,
	}, nil
}

func (s *fakeAgentStore) ListSkillRefs(ctx context.Context, agentID string) ([]agent.SkillRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.agents[agentID]; !ok {
		return nil, agent.ErrAgentNotFound
	}
	out := make([]agent.SkillRef, 0, len(s.skills[agentID]))
	for _, id := range s.skills[agentID] {
		out = append(out, agent.SkillRef{Name: id})
	}
	return out, nil
}

func (s *fakeAgentStore) ListMCPRefs(ctx context.Context, agentID string) ([]agent.MCPRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.agents[agentID]; !ok {
		return nil, agent.ErrAgentNotFound
	}
	out := make([]agent.MCPRef, 0, len(s.mcps[agentID]))
	for _, id := range s.mcps[agentID] {
		out = append(out, agent.MCPRef{Name: id})
	}
	return out, nil
}

func (s *fakeAgentStore) Import(ctx context.Context, p agent.ImportParams) (agent.AgentRow, error) {
	row, err := s.CreateAgentWithAdmin(ctx, p.Create)
	if err != nil {
		return agent.AgentRow{}, err
	}
	s.mu.Lock()
	s.skills[row.AgentID] = append([]string{}, p.SkillIDs...)
	s.mcps[row.AgentID] = append([]string{}, p.MCPIIDs...)
	s.mu.Unlock()
	return row, nil
}

func (s *fakeAgentStore) ResolveSkillByName(ctx context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.skillByName[name]
	if !ok {
		return "", agent.ErrSkillNotFound
	}
	return id, nil
}

func (s *fakeAgentStore) ResolveMCPByName(ctx context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.mcpByName[name]
	if !ok {
		return "", agent.ErrMCPNotFound
	}
	return id, nil
}

func (s *fakeAgentStore) ResolveTeamModelByProviderName(ctx context.Context, teamID, provider, modelName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.modelByKey[teamID+":"+provider+":"+modelName]
	if !ok {
		return "", agent.ErrModelNotMatched
	}
	return id, nil
}

func (s *fakeAgentStore) TeamModelExists(ctx context.Context, teamID, modelID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modelExists[teamID+":"+modelID], nil
}

// fakeRBACAgentStore satisfies rbac.Store for the agent handler tests, backed by
// the fakeAgentStore's membership map.
type fakeRBACAgentStore struct {
	s *fakeAgentStore
}

func (f *fakeRBACAgentStore) GetTeamMemberRole(ctx context.Context, teamID, userID string) (string, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	role, ok := f.s.teamMembers[teamID+":"+userID]
	if !ok {
		return "", rbac.ErrNotFound
	}
	return role, nil
}
func (f *fakeRBACAgentStore) IsTeamOwner(ctx context.Context, teamID, userID string) (bool, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.teamMembers[teamID+":"+userID] == "owner", nil
}
func (f *fakeRBACAgentStore) GetAgentMemberRole(ctx context.Context, agentID, userID string) (string, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	role, ok := f.s.members[agentID+":"+userID]
	if !ok {
		return "", rbac.ErrNotFound
	}
	return role, nil
}
func (f *fakeRBACAgentStore) GetAgentTeamID(ctx context.Context, agentID string) (string, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	row, ok := f.s.agents[agentID]
	if !ok {
		return "", rbac.ErrNotFound
	}
	return row.TeamID, nil
}
func (f *fakeRBACAgentStore) ResolveAgent(ctx context.Context, p rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if p.AgentID != "" {
		row, ok := f.s.agents[p.AgentID]
		if !ok || row.DeletedAt != nil {
			return rbac.AgentResolution{}, rbac.ErrNotFound
		}
		return rbac.AgentResolution{AgentID: row.AgentID, TeamID: row.TeamID}, nil
	}
	teamID := p.TeamID
	if teamID == "" {
		// no team context: find by name; ambiguous if >1
		var matches []rbac.AgentResolution
		for _, row := range f.s.agents {
			if row.Name == p.Name && row.DeletedAt == nil {
				matches = append(matches, rbac.AgentResolution{AgentID: row.AgentID, TeamID: row.TeamID})
			}
		}
		if len(matches) == 0 {
			return rbac.AgentResolution{}, rbac.ErrNotFound
		}
		if len(matches) > 1 {
			return rbac.AgentResolution{}, rbac.ErrAmbiguous
		}
		return matches[0], nil
	}
	id, ok := f.s.byTeamName[teamID+":"+p.Name]
	if !ok {
		return rbac.AgentResolution{}, rbac.ErrNotFound
	}
	return rbac.AgentResolution{AgentID: id, TeamID: teamID}, nil
}
