package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// loadStrategyOnDemand mirrors plugin.LoadStrategyOnDemand without importing
// the plugin package (store/pg stays decoupled from the plugin subdomain).
const loadStrategyOnDemand = "on_demand"

// AgentStore implements agent.Store against the agents / agent_members /
// agent_skills / agent_mcp_servers / team_models tables. It is the concrete
// implementation used by the admin agent handler. JSONB columns
// (tool_groups/extra_config) are []byte at the sqlc layer; this store
// marshals/unmarshals at the boundary and preserves the tool_groups three-state
// (NULL → all, [] → none, [...] → subset).
type AgentStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewAgentStore builds an AgentStore against the given pool.
func NewAgentStore(pool *pgxpool.Pool) *AgentStore {
	return &AgentStore{pool: pool, q: gen.New(pool)}
}

// Compile-time check: *AgentStore satisfies agent.Store.
var _ agent.Store = (*AgentStore)(nil)

// CreateAgentWithAdmin inserts the agent and an admin agent_members row for the
// creator in one transaction (spec: Agent 创建 Handler 事务). Either both
// persist or neither does.
func (s *AgentStore) CreateAgentWithAdmin(ctx context.Context, p agent.CreateAgentParams) (agent.AgentRow, error) {
	return s.createInTx(ctx, p, p.CreatedBy, nil, nil)
}

// createInTx runs the create transaction shared by Create / Duplicate / Import.
// skillIDs / mcpIDs link the new agent to already-resolved skills / MCP servers
// (empty for Create; populated for Import; Duplicate uses the copy queries).
func (s *AgentStore) createInTx(ctx context.Context, p agent.CreateAgentParams, operatorID string, skillIDs, mcpIDs []string) (agent.AgentRow, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return agent.AgentRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	created, err := q.CreateAgent(ctx, gen.CreateAgentParams{
		AgentID:                p.AgentID,
		Name:                   p.Name,
		Description:            p.Description,
		Soul:                   p.Soul,
		Avatar:                 ptrIfSet(p.Avatar),
		ModelName:              ptrIfSet(p.ModelName),
		ToolGroups:             toolGroupsBytes(p.ToolGroups, p.ToolGroupsAll),
		ThinkingEnabled:        p.ThinkingEnabled,
		ReasoningEffort:        p.ReasoningEffort,
		Status:                 p.Status,
		TeamID:                 p.TeamID,
		Visibility:             p.Visibility,
		SubagentEnabled:        p.SubagentEnabled,
		MaxConcurrentSubagents: p.MaxConcurrentSubagents,
		ExtraConfig:            jsonBytes(p.ExtraConfig),
		CreatedBy:              p.CreatedBy,
	})
	if err != nil {
		return agent.AgentRow{}, err
	}
	op := operatorID
	if err := q.AddAgentMember(ctx, gen.AddAgentMemberParams{
		AgentID: created.AgentID,
		UserID:  operatorID,
		Role:    "admin",
		AddedBy: &op,
	}); err != nil {
		return agent.AgentRow{}, err
	}
	for _, sid := range skillIDs {
		if err := q.CreateAgentSkill(ctx, gen.CreateAgentSkillParams{
			AgentID:      created.AgentID,
			SkillID:      sid,
			LoadStrategy: loadStrategyOnDemand,
		}); err != nil {
			return agent.AgentRow{}, err
		}
	}
	for _, mid := range mcpIDs {
		if err := q.CreateAgentMcpServer(ctx, gen.CreateAgentMcpServerParams{
			AgentID:     created.AgentID,
			McpServerID: mid,
		}); err != nil {
			return agent.AgentRow{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return agent.AgentRow{}, err
	}
	return agentRowFromGen(created, ""), nil
}

// GetAgentByTeamAndName returns the live agent by team + name.
func (s *AgentStore) GetAgentByTeamAndName(ctx context.Context, teamID, name string) (agent.AgentRow, error) {
	row, err := s.q.GetAgentByTeamAndName(ctx, gen.GetAgentByTeamAndNameParams{TeamID: teamID, Name: name})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentRow{}, agent.ErrAgentNotFound
		}
		return agent.AgentRow{}, err
	}
	out := agentRowFromGen(row, "")
	return out, nil
}

// GetAgentByID returns the agent by id (unscoped: tombstoned rows included).
func (s *AgentStore) GetAgentByID(ctx context.Context, agentID string) (agent.AgentRow, error) {
	row, err := s.q.GetAgentByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentRow{}, agent.ErrAgentNotFound
		}
		return agent.AgentRow{}, err
	}
	return agentRowFromGen(row, ""), nil
}

// ListAgentsByTeam returns a filtered page + total.
func (s *AgentStore) ListAgentsByTeam(ctx context.Context, f agent.ListFilter) ([]agent.AgentRow, int64, error) {
	rows, err := s.q.ListAgentsByTeam(ctx, gen.ListAgentsByTeamParams{
		TeamID:       f.TeamID,
		StatusFilter: f.Status,
		Q:            f.Q,
		Limit:        clampInt32(f.PageSize),
		Offset:       clampInt32(f.Offset),
	})
	if err != nil {
		return nil, 0, err
	}
	total, err := s.q.CountAgentsByTeamFiltered(ctx, gen.CountAgentsByTeamFilteredParams{
		TeamID:       f.TeamID,
		StatusFilter: f.Status,
		Q:            f.Q,
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]agent.AgentRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, agentRowFromGen(gen.Agent{
			AgentID:                r.AgentID,
			Name:                   r.Name,
			Description:            r.Description,
			Soul:                   r.Soul,
			Avatar:                 r.Avatar,
			ModelName:              r.ModelName,
			ToolGroups:             r.ToolGroups,
			ThinkingEnabled:        r.ThinkingEnabled,
			ReasoningEffort:        r.ReasoningEffort,
			Status:                 r.Status,
			TeamID:                 r.TeamID,
			Visibility:             r.Visibility,
			SubagentEnabled:        r.SubagentEnabled,
			MaxConcurrentSubagents: r.MaxConcurrentSubagents,
			AgentCard:              r.AgentCard,
			ExtraConfig:            r.ExtraConfig,
			CreatedBy:              r.CreatedBy,
			CreatedAt:              r.CreatedAt,
			UpdatedAt:              r.UpdatedAt,
			DeletedAt:              r.DeletedAt,
		}, r.TeamName))
	}
	return out, total, nil
}

// ListPublicAgents returns the platform public catalog.
func (s *AgentStore) ListPublicAgents(ctx context.Context, teamIDFilter string, pageSize, offset int) ([]agent.AgentRow, error) {
	rows, err := s.q.ListPublicAgents(ctx, gen.ListPublicAgentsParams{
		TeamIDFilter: teamIDFilter,
		Limit:        clampInt32(pageSize),
		Offset:       clampInt32(offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]agent.AgentRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, agent.AgentRow{
			AgentID:     r.AgentID,
			Name:        r.Name,
			TeamID:      r.TeamID,
			TeamName:    r.TeamName,
			Description: r.Description,
			Avatar:      valOrEmpty(r.Avatar),
			UpdatedAt:   r.UpdatedAt.Time,
		})
	}
	return out, nil
}

// UpdateAgent applies a partial patch by loading the current row and writing a
// full-row UPDATE with changed fields substituted. tool_groups honors the
// three-state via ToolGroupsSet/ToolGroupsAll.
func (s *AgentStore) UpdateAgent(ctx context.Context, agentID string, p agent.UpdateAgentParams) (agent.AgentRow, error) {
	current, err := s.q.GetAgentByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentRow{}, agent.ErrAgentNotFound
		}
		return agent.AgentRow{}, err
	}

	row, err := s.q.UpdateAgent(ctx, mergeUpdateParams(agentID, current, p))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentRow{}, agent.ErrAgentNotFound
		}
		return agent.AgentRow{}, err
	}
	return agentRowFromGen(row, ""), nil
}

// mergeUpdateParams builds the full-row UPDATE params by substituting changed
// fields from the patch into the current row. Nullable avatar/model_name use
// ptrIfSet (non-nil "" clears to NULL); tool_groups honors the three-state via
// ToolGroupsSet/ToolGroupsAll.
func mergeUpdateParams(agentID string, current gen.Agent, p agent.UpdateAgentParams) gen.UpdateAgentParams {
	avatar := current.Avatar
	if p.Avatar != nil {
		avatar = ptrIfSet(*p.Avatar)
	}
	modelName := current.ModelName
	if p.ModelName != nil {
		modelName = ptrIfSet(*p.ModelName)
	}
	toolGroups := current.ToolGroups
	if p.ToolGroupsSet {
		toolGroups = toolGroupsBytes(p.ToolGroups, p.ToolGroupsAll)
	}
	extraConfig := current.ExtraConfig
	if p.ExtraConfig != nil {
		extraConfig = jsonBytes(*p.ExtraConfig)
	}
	maxConcurrent := current.MaxConcurrentSubagents
	if p.MaxConcurrentSubagents != nil {
		maxConcurrent = clampInt32(*p.MaxConcurrentSubagents)
	}
	return gen.UpdateAgentParams{
		AgentID:                agentID,
		Name:                   ptrStringOr(p.Name, current.Name),
		Description:            ptrStringOr(p.Description, current.Description),
		Soul:                   ptrStringOr(p.Soul, current.Soul),
		Avatar:                 avatar,
		ModelName:              modelName,
		ToolGroups:             toolGroups,
		ThinkingEnabled:        ptrBoolOr(p.ThinkingEnabled, current.ThinkingEnabled),
		ReasoningEffort:        ptrStringOr(p.ReasoningEffort, current.ReasoningEffort),
		Visibility:             ptrStringOr(p.Visibility, current.Visibility),
		SubagentEnabled:        ptrBoolOr(p.SubagentEnabled, current.SubagentEnabled),
		MaxConcurrentSubagents: maxConcurrent,
		ExtraConfig:            extraConfig,
	}
}

// ptrStringOr returns *p when non-nil, else fallback.
func ptrStringOr(p *string, fallback string) string {
	if p != nil {
		return *p
	}
	return fallback
}

// ptrBoolOr returns *p when non-nil, else fallback.
func ptrBoolOr(p *bool, fallback bool) bool {
	if p != nil {
		return *p
	}
	return fallback
}

// UpdateStatus moves the agent through the lifecycle.
func (s *AgentStore) UpdateStatus(ctx context.Context, agentID, status string) error {
	return s.q.UpdateAgentStatus(ctx, gen.UpdateAgentStatusParams{AgentID: agentID, Status: status})
}

// UpdateStatusTx is the transaction-scoped variant of UpdateStatus. It binds a
// fresh *gen.Queries to tx so the status move commits/rolls back with the
// caller's other writes (publish + first-publish credentials).
func (s *AgentStore) UpdateStatusTx(ctx context.Context, tx pgx.Tx, agentID, status string) error {
	return s.q.WithTx(tx).UpdateAgentStatus(ctx, gen.UpdateAgentStatusParams{AgentID: agentID, Status: status})
}

// RunInTx runs fn inside a single PostgreSQL transaction. The tx is handed to
// fn so it can run multiple operations atomically; a non-nil return (or panic)
// rolls back. Used by the publish handler to bind the status move with the
// first-publish credential mint (spec: OnFirstPublish 事务集成).
func (s *AgentStore) RunInTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SoftDelete tombstones the agent.
func (s *AgentStore) SoftDelete(ctx context.Context, agentID string) error {
	return s.q.SoftDeleteAgent(ctx, agentID)
}

// Duplicate clones the agent + skill/mcp links in one transaction. The new agent
// is draft + private with the operator as its sole admin (spec: 复制 Handler
// 关联表).
func (s *AgentStore) Duplicate(ctx context.Context, p agent.DuplicateParams) (agent.AgentRow, error) {
	src, err := s.q.GetAgentByID(ctx, p.SourceAgentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentRow{}, agent.ErrAgentNotFound
		}
		return agent.AgentRow{}, err
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return agent.AgentRow{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	created, err := q.CreateAgent(ctx, gen.CreateAgentParams{
		AgentID:                p.NewAgentID,
		Name:                   p.NewName,
		Description:            src.Description,
		Soul:                   src.Soul,
		Avatar:                 src.Avatar,
		ModelName:              src.ModelName,
		ToolGroups:             src.ToolGroups,
		ThinkingEnabled:        src.ThinkingEnabled,
		ReasoningEffort:        src.ReasoningEffort,
		Status:                 agent.StatusDraft,
		TeamID:                 src.TeamID,
		Visibility:             agent.VisibilityPrivate,
		SubagentEnabled:        src.SubagentEnabled,
		MaxConcurrentSubagents: src.MaxConcurrentSubagents,
		ExtraConfig:            src.ExtraConfig,
		CreatedBy:              p.OperatorID,
	})
	if err != nil {
		return agent.AgentRow{}, err
	}
	op := p.OperatorID
	if err := q.AddAgentMember(ctx, gen.AddAgentMemberParams{
		AgentID: created.AgentID,
		UserID:  p.OperatorID,
		Role:    "admin",
		AddedBy: &op,
	}); err != nil {
		return agent.AgentRow{}, err
	}
	if err := q.CopyAgentSkills(ctx, gen.CopyAgentSkillsParams{AgentID: p.SourceAgentID, AgentID_2: p.NewAgentID}); err != nil {
		return agent.AgentRow{}, err
	}
	if err := q.CopyAgentMcpServers(ctx, gen.CopyAgentMcpServersParams{AgentID: p.SourceAgentID, AgentID_2: p.NewAgentID}); err != nil {
		return agent.AgentRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return agent.AgentRow{}, err
	}
	return agentRowFromGen(created, ""), nil
}

// BuildExport assembles the portable export payload: agent fields + resolved
// model/skill/mcp references by name (not id).
// ListSkillRefs returns the (name, version) of every skill bound to the agent,
// for AgentResponse echo. Mirrors the BuildExport skill-ref assembly.
func (s *AgentStore) ListSkillRefs(ctx context.Context, agentID string) ([]agent.SkillRef, error) {
	rows, err := s.q.ListAgentSkillRefs(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]agent.SkillRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, agent.SkillRef{Name: r.Name, Version: r.Version})
	}
	return out, nil
}

// ListMCPRefs returns the name of every MCP server bound to the agent, for
// AgentResponse echo.
func (s *AgentStore) ListMCPRefs(ctx context.Context, agentID string) ([]agent.MCPRef, error) {
	names, err := s.q.ListAgentMCPRefs(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]agent.MCPRef, 0, len(names))
	for _, n := range names {
		out = append(out, agent.MCPRef{Name: n})
	}
	return out, nil
}

func (s *AgentStore) BuildExport(ctx context.Context, agentID string) (agent.AgentExportData, error) {
	row, err := s.q.GetAgentByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return agent.AgentExportData{}, agent.ErrAgentNotFound
		}
		return agent.AgentExportData{}, err
	}
	groups, all := decodeToolGroups(row.ToolGroups)

	var modelRef *agent.ModelRef
	if row.ModelName != nil && *row.ModelName != "" {
		mr, mErr := s.q.GetAgentModelRef(ctx, agentID)
		if mErr == nil {
			modelRef = &agent.ModelRef{Provider: mr.Provider, ModelName: mr.ModelName}
		}
	}

	skillRows, err := s.q.ListAgentSkillRefs(ctx, agentID)
	if err != nil {
		return agent.AgentExportData{}, err
	}
	skills := make([]agent.SkillRef, 0, len(skillRows))
	for _, sr := range skillRows {
		skills = append(skills, agent.SkillRef{Name: sr.Name, Version: sr.Version})
	}

	mcpNames, err := s.q.ListAgentMCPRefs(ctx, agentID)
	if err != nil {
		return agent.AgentExportData{}, err
	}
	mcps := make([]agent.MCPRef, 0, len(mcpNames))
	for _, n := range mcpNames {
		mcps = append(mcps, agent.MCPRef{Name: n})
	}

	return agent.AgentExportData{
		Name:                   row.Name,
		Soul:                   row.Soul,
		Model:                  modelRef,
		ToolGroups:             groups,
		ToolGroupsAll:          all,
		Skills:                 skills,
		MCPServers:             mcps,
		ThinkingEnabled:        row.ThinkingEnabled,
		ReasoningEffort:        row.ReasoningEffort,
		SubagentEnabled:        row.SubagentEnabled,
		MaxConcurrentSubagents: row.MaxConcurrentSubagents,
		ExtraConfig:            mapFromJSON(row.ExtraConfig),
	}, nil
}

// Import inserts an agent from a resolved export in one transaction.
func (s *AgentStore) Import(ctx context.Context, p agent.ImportParams) (agent.AgentRow, error) {
	return s.createInTx(ctx, p.Create, p.Create.CreatedBy, p.SkillIDs, p.MCPIIDs)
}

// --- import/publish validation -------------------------------------------

// ResolveSkillByName returns the enabled skill id by name.
func (s *AgentStore) ResolveSkillByName(ctx context.Context, name string) (string, error) {
	row, err := s.q.GetEnabledSkillByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", agent.ErrSkillNotFound
		}
		return "", err
	}
	return row.SkillID, nil
}

// ResolveMCPByName returns the enabled MCP server id by name.
func (s *AgentStore) ResolveMCPByName(ctx context.Context, name string) (string, error) {
	row, err := s.q.GetEnabledMCPByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", agent.ErrMCPNotFound
		}
		return "", err
	}
	return row.McpServerID, nil
}

// ResolveTeamModelByProviderName returns the team's enabled model id matching
// the portable (provider, model_name) pair (import validation).
func (s *AgentStore) ResolveTeamModelByProviderName(ctx context.Context, teamID, provider, modelName string) (string, error) {
	row, err := s.q.GetTeamModelByProviderAndName(ctx, gen.GetTeamModelByProviderAndNameParams{
		TeamID:    teamID,
		Provider:  provider,
		ModelName: modelName,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", agent.ErrModelNotMatched
		}
		return "", err
	}
	return row.ID, nil
}

// TeamModelExists reports whether the team's model id exists and is enabled
// (publish validation of agents.model_name). A disabled model yields false.
func (s *AgentStore) TeamModelExists(ctx context.Context, teamID, modelID string) (bool, error) {
	row, err := s.q.GetTeamModelByID(ctx, gen.GetTeamModelByIDParams{ID: modelID, TeamID: teamID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return row.Enabled, nil
}

// --- helpers --------------------------------------------------------------

// agentRowFromGen maps a gen.Agent row (+ optional team name) to the domain row.
// tool_groups three-state is decoded; nullable avatar/model_name collapse to "".
func agentRowFromGen(a gen.Agent, teamName string) agent.AgentRow {
	groups, all := decodeToolGroups(a.ToolGroups)
	return agent.AgentRow{
		AgentID:                a.AgentID,
		Name:                   a.Name,
		Description:            a.Description,
		Soul:                   a.Soul,
		Avatar:                 valOrEmpty(a.Avatar),
		ModelName:              valOrEmpty(a.ModelName),
		ToolGroups:             groups,
		ToolGroupsAll:          all,
		ThinkingEnabled:        a.ThinkingEnabled,
		ReasoningEffort:        a.ReasoningEffort,
		Status:                 a.Status,
		TeamID:                 a.TeamID,
		TeamName:               teamName,
		Visibility:             a.Visibility,
		SubagentEnabled:        a.SubagentEnabled,
		MaxConcurrentSubagents: a.MaxConcurrentSubagents,
		ExtraConfig:            mapFromJSON(a.ExtraConfig),
		CreatedBy:              a.CreatedBy,
		CreatedAt:              a.CreatedAt.Time,
		UpdatedAt:              a.UpdatedAt.Time,
	}
}

// decodeToolGroups maps the JSONB []byte to the three-state: nil/empty byte
// slice (NULL) → all=true; "[]" → none (empty slice, all=false); "[...]" → the
// subset. Mirrors the plugin loader's GetAgentToolGroups semantics.
func decodeToolGroups(b []byte) (groups []string, all bool) {
	if len(b) == 0 {
		return nil, true // NULL → load all
	}
	return sliceStringFromJSON(b), false
}

// toolGroupsBytes encodes the three-state back to JSONB []byte: all=true → nil
// (NULL); otherwise the JSON array (empty slice → "[]").
func toolGroupsBytes(groups []string, all bool) []byte {
	if all {
		return nil
	}
	if groups == nil {
		return []byte("[]")
	}
	return jsonBytes(groups)
}
