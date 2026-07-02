package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// PluginStore implements plugin.Store against the skills_registry /
// mcp_servers / agent_skills / agent_mcp_servers / agents tables. It is the
// concrete implementation used by the admin handler (Skill/MCP CRUD + agent
// capability links) and the worker loader (LoadCapabilities).
//
// JSONB columns (headers/env/args/allowed_tools/override_config/tool_groups)
// are []byte at the sqlc layer; this store marshals/unmarshals at the boundary.
// MCP header encryption is the handler's responsibility — the store stores
// whatever ciphertext-marked JSON it is given.
type PluginStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewPluginStore builds a PluginStore against the given pool.
func NewPluginStore(pool *pgxpool.Pool) *PluginStore {
	return &PluginStore{pool: pool, q: gen.New(pool)}
}

// Compile-time check: *PluginStore satisfies plugin.Store.
var _ plugin.Store = (*PluginStore)(nil)

// --- Skill registry ------------------------------------------------------

func (s *PluginStore) CreateSkill(ctx context.Context, p plugin.CreateSkillParams) (plugin.SkillRow, error) {
	row, err := s.q.CreateSkill(ctx, gen.CreateSkillParams{
		SkillID:       p.SkillID,
		Name:          p.Name,
		Description:   p.Description,
		Version:       p.Version,
		SkillSource:   p.SkillSource,
		StorageUrl:    p.StorageURL,
		StorageSize:   p.StorageSize,
		StorageSha256: p.StorageSHA256,
		License:       p.License,
		Compatibility: p.Compatibility,
		AllowedTools:  jsonBytes(p.AllowedTools),
		Enabled:       p.Enabled,
		Status:        p.Status,
		CreatedBy:     p.CreatedBy,
	})
	if err != nil {
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

func (s *PluginStore) GetSkill(ctx context.Context, skillID string) (plugin.SkillRow, error) {
	row, err := s.q.GetSkillByID(ctx, skillID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

func (s *PluginStore) GetSkillByName(ctx context.Context, name string) (plugin.SkillRow, error) {
	row, err := s.q.GetSkillByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

func (s *PluginStore) ListSkills(ctx context.Context, scope plugin.ListScope, ownerUserID string) ([]plugin.SkillRow, error) {
	var rows []gen.SkillsRegistry
	var err error
	switch scope {
	case plugin.ScopeMine:
		owner := &ownerUserID
		rows, err = s.q.ListSkillsByOwner(ctx, owner)
	case plugin.ScopeAll:
		rows, err = s.q.ListSkills(ctx)
	default: // ScopePublished
		rows, err = s.q.ListPublishedSkills(ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]plugin.SkillRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, skillRowFromGen(r))
	}
	return out, nil
}

func (s *PluginStore) UpdateSkill(ctx context.Context, skillID string, p plugin.UpdateSkillParams) (plugin.SkillRow, error) {
	// Load current to support partial patch via full-row UPDATE.
	current, err := s.q.GetSkillByID(ctx, skillID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	description := current.Description
	if p.Description != nil {
		description = *p.Description
	}
	version := current.Version
	if p.Version != nil {
		version = *p.Version
	}
	storageURL := current.StorageUrl
	if p.StorageURL != nil {
		storageURL = *p.StorageURL
	}
	storageSize := current.StorageSize
	if p.StorageSize != nil {
		storageSize = p.StorageSize
	}
	storageSHA := current.StorageSha256
	if p.StorageSHA256 != nil {
		storageSHA = p.StorageSHA256
	}
	license := current.License
	if p.License != nil {
		license = p.License
	}
	compat := current.Compatibility
	if p.Compatibility != nil {
		compat = p.Compatibility
	}
	allowedTools := current.AllowedTools
	if p.AllowedTools != nil {
		allowedTools = jsonBytes(*p.AllowedTools)
	}
	enabled := current.Enabled
	if p.Enabled != nil {
		enabled = *p.Enabled
	}

	row, err := s.q.UpdateSkill(ctx, gen.UpdateSkillParams{
		SkillID:       skillID,
		Description:   description,
		Version:       version,
		StorageUrl:    storageURL,
		StorageSize:   storageSize,
		StorageSha256: storageSHA,
		License:       license,
		Compatibility: compat,
		AllowedTools:  allowedTools,
		Enabled:       enabled,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

func (s *PluginStore) DeleteSkill(ctx context.Context, skillID string) error {
	return s.q.DeleteSkill(ctx, skillID)
}

func (s *PluginStore) CountAgentSkills(ctx context.Context, skillID string) (int64, error) {
	return s.q.CountAgentSkills(ctx, skillID)
}

func (s *PluginStore) ListAgentsUsingSkill(ctx context.Context, skillID string) ([]plugin.AgentRef, error) {
	rows, err := s.q.ListAgentsUsingSkill(ctx, skillID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.AgentRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, plugin.AgentRef{AgentID: r.AgentID, Name: r.Name})
	}
	return out, nil
}

func (s *PluginStore) DeleteAgentSkills(ctx context.Context, skillID string) error {
	return s.q.DeleteAgentSkills(ctx, skillID)
}

// ReviewSkill flips status pending→published/rejected and stamps the reviewer.
// action is "approve" (→published) or "reject" (→rejected, with reason). The
// handler guards against reviewing non-pending rows (409 invalid_state); the
// store returns ErrSkillNotFound on a missing row.
func (s *PluginStore) ReviewSkill(ctx context.Context, skillID, reviewerUserID, action, rejectReason string) (plugin.SkillRow, error) {
	status := plugin.StatusPublished
	var reason *string
	if action == "reject" {
		status = plugin.StatusRejected
		if rejectReason != "" {
			r := rejectReason
			reason = &r
		}
	}
	reviewer := reviewerUserID
	row, err := s.q.ReviewSkill(ctx, gen.ReviewSkillParams{
		SkillID:      skillID,
		Status:       status,
		ReviewedBy:   &reviewer,
		RejectReason: reason,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

// SetSkillVisibility toggles enabled (admin take-down switch).
func (s *PluginStore) SetSkillVisibility(ctx context.Context, skillID string, enabled bool) (plugin.SkillRow, error) {
	row, err := s.q.SetSkillVisibility(ctx, gen.SetSkillVisibilityParams{
		SkillID: skillID,
		Enabled: enabled,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.SkillRow{}, plugin.ErrSkillNotFound
		}
		return plugin.SkillRow{}, err
	}
	return skillRowFromGen(row), nil
}

// --- MCP registry --------------------------------------------------------

func (s *PluginStore) CreateMCPServer(ctx context.Context, p plugin.CreateMCPServerParams) (plugin.MCPServerRow, error) {
	row, err := s.q.CreateMCPServer(ctx, gen.CreateMCPServerParams{
		McpServerID:       p.McpServerID,
		Name:              p.Name,
		Description:       p.Description,
		TransportType:     p.TransportType,
		Command:           p.Command,
		Args:              jsonBytes(p.Args),
		Env:               jsonBytes(p.Env),
		ServerUrl:         p.ServerURL,
		Headers:           jsonBytes(p.Headers),
		OauthConfig:       jsonBytes(p.OAuthConfig),
		CallbackEnabled:   p.CallbackEnabled,
		CallbackParamName: p.CallbackParam,
		ToolSearchEnabled: p.ToolSearchEnabled,
		Enabled:           p.Enabled,
		Status:            p.Status,
		CreatedBy:         p.CreatedBy,
	})
	if err != nil {
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

func (s *PluginStore) GetMCPServer(ctx context.Context, mcpServerID string) (plugin.MCPServerRow, error) {
	row, err := s.q.GetMCPServerByID(ctx, mcpServerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

func (s *PluginStore) GetMCPServerByName(ctx context.Context, name string) (plugin.MCPServerRow, error) {
	row, err := s.q.GetMCPServerByName(ctx, name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

func (s *PluginStore) ListMCPServers(ctx context.Context, scope plugin.ListScope, ownerUserID string) ([]plugin.MCPServerRow, error) {
	var rows []gen.McpServer
	var err error
	switch scope {
	case plugin.ScopeMine:
		owner := &ownerUserID
		rows, err = s.q.ListMCPServersByOwner(ctx, owner)
	case plugin.ScopeAll:
		rows, err = s.q.ListMCPServers(ctx)
	default: // ScopePublished
		rows, err = s.q.ListPublishedMCPServers(ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]plugin.MCPServerRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpRowFromGen(r))
	}
	return out, nil
}

func (s *PluginStore) UpdateMCPServer(ctx context.Context, mcpServerID string, p plugin.UpdateMCPServerParams) (plugin.MCPServerRow, error) {
	current, err := s.q.GetMCPServerByID(ctx, mcpServerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}

	row, err := s.q.UpdateMCPServer(ctx, mergeMCPServerParams(mcpServerID, current, p))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

// mergeMCPServerParams builds the full-row UPDATE params by layering the patch
// onto the current row (substituting the new value for set fields, keeping the
// current value for unset ones). Extracted from UpdateMCPServer to keep its
// cyclomatic complexity under the lint cap.
func mergeMCPServerParams(mcpServerID string, current gen.McpServer, p plugin.UpdateMCPServerParams) gen.UpdateMCPServerParams {
	description := current.Description
	if p.Description != nil {
		description = *p.Description
	}
	transport := current.TransportType
	if p.TransportType != nil {
		transport = *p.TransportType
	}
	command := current.Command
	if p.Command != nil {
		command = p.Command
	}
	args := current.Args
	if p.Args != nil {
		args = jsonBytes(*p.Args)
	}
	env := current.Env
	if p.Env != nil {
		env = jsonBytes(*p.Env)
	}
	serverURL := current.ServerUrl
	if p.ServerURL != nil {
		serverURL = p.ServerURL
	}
	headers := current.Headers
	if p.Headers != nil {
		headers = jsonBytes(*p.Headers)
	}
	oauth := current.OauthConfig
	if p.OAuthConfig != nil {
		oauth = jsonBytes(*p.OAuthConfig)
	}
	callbackEnabled := current.CallbackEnabled
	if p.CallbackEnabled != nil {
		callbackEnabled = *p.CallbackEnabled
	}
	callbackParam := current.CallbackParamName
	if p.CallbackParam != nil {
		callbackParam = p.CallbackParam
	}
	toolSearch := current.ToolSearchEnabled
	if p.ToolSearchEnabled != nil {
		toolSearch = *p.ToolSearchEnabled
	}
	enabled := current.Enabled
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	return gen.UpdateMCPServerParams{
		McpServerID:       mcpServerID,
		Description:       description,
		TransportType:     transport,
		Command:           command,
		Args:              args,
		Env:               env,
		ServerUrl:         serverURL,
		Headers:           headers,
		OauthConfig:       oauth,
		CallbackEnabled:   callbackEnabled,
		CallbackParamName: callbackParam,
		ToolSearchEnabled: toolSearch,
		Enabled:           enabled,
	}
}

func (s *PluginStore) DeleteMCPServer(ctx context.Context, mcpServerID string) error {
	return s.q.DeleteMCPServer(ctx, mcpServerID)
}

func (s *PluginStore) CountAgentMCPServers(ctx context.Context, mcpServerID string) (int64, error) {
	return s.q.CountAgentMCPServers(ctx, mcpServerID)
}

func (s *PluginStore) ListAgentsUsingMCPServer(ctx context.Context, mcpServerID string) ([]plugin.AgentRef, error) {
	rows, err := s.q.ListAgentsUsingMCPServer(ctx, mcpServerID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.AgentRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, plugin.AgentRef{AgentID: r.AgentID, Name: r.Name})
	}
	return out, nil
}

func (s *PluginStore) DeleteAgentMCPServers(ctx context.Context, mcpServerID string) error {
	return s.q.DeleteAgentMCPServers(ctx, mcpServerID)
}

// ReviewMCPServer flips status pending→published/rejected and stamps the
// reviewer. See ReviewSkill for semantics.
func (s *PluginStore) ReviewMCPServer(ctx context.Context, mcpServerID, reviewerUserID, action, rejectReason string) (plugin.MCPServerRow, error) {
	status := plugin.StatusPublished
	var reason *string
	if action == "reject" {
		status = plugin.StatusRejected
		if rejectReason != "" {
			r := rejectReason
			reason = &r
		}
	}
	reviewer := reviewerUserID
	row, err := s.q.ReviewMCPServer(ctx, gen.ReviewMCPServerParams{
		McpServerID:  mcpServerID,
		Status:       status,
		ReviewedBy:   &reviewer,
		RejectReason: reason,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

// SetMCPVisibility toggles enabled (admin take-down switch).
func (s *PluginStore) SetMCPVisibility(ctx context.Context, mcpServerID string, enabled bool) (plugin.MCPServerRow, error) {
	row, err := s.q.SetMCPVisibility(ctx, gen.SetMCPVisibilityParams{
		McpServerID: mcpServerID,
		Enabled:     enabled,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
		}
		return plugin.MCPServerRow{}, err
	}
	return mcpRowFromGen(row), nil
}

// --- Agent capability links (transactional full-replace) -----------------

// ReplaceAgentSkills atomically replaces the agent's skill set. DELETE all
// existing links, then INSERT the new set inside one transaction.
func (s *PluginStore) ReplaceAgentSkills(ctx context.Context, agentID string, skillIDs []string) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := s.q.WithTx(tx)
	if err := q.DeleteAgentSkillsByAgent(ctx, agentID); err != nil {
		return err
	}
	for _, sid := range skillIDs {
		if err := q.CreateAgentSkill(ctx, gen.CreateAgentSkillParams{
			AgentID:      agentID,
			SkillID:      sid,
			LoadStrategy: plugin.LoadStrategyOnDemand,
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ReplaceAgentMCPServers atomically replaces the agent's MCP links + overrides.
func (s *PluginStore) ReplaceAgentMCPServers(ctx context.Context, agentID string, links []plugin.AgentMCPLink) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := s.q.WithTx(tx)
	if err := q.DeleteAgentMCPServersByAgent(ctx, agentID); err != nil {
		return err
	}
	for _, l := range links {
		if err := q.CreateAgentMcpServer(ctx, gen.CreateAgentMcpServerParams{
			AgentID:        agentID,
			McpServerID:    l.McpServerID,
			OverrideConfig: jsonBytes(l.OverrideConfig),
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// --- Agent capability load (worker) --------------------------------------

func (s *PluginStore) ListEnabledSkillsForAgent(ctx context.Context, agentID string) ([]plugin.SkillRow, error) {
	rows, err := s.q.ListEnabledSkillsForAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.SkillRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, skillRowFromGen(r))
	}
	return out, nil
}

func (s *PluginStore) ListEnabledMCPServersForAgent(ctx context.Context, agentID string) ([]plugin.MCPServerRow, error) {
	rows, err := s.q.ListEnabledMCPServersForAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.MCPServerRow, 0, len(rows))
	for _, r := range rows {
		row := mcpRowFromGen(gen.McpServer{
			McpServerID:       r.McpServerID,
			Name:              r.Name,
			Description:       r.Description,
			TransportType:     r.TransportType,
			Command:           r.Command,
			Args:              r.Args,
			Env:               r.Env,
			ServerUrl:         r.ServerUrl,
			Headers:           r.Headers,
			OauthConfig:       r.OauthConfig,
			CallbackEnabled:   r.CallbackEnabled,
			CallbackParamName: r.CallbackParamName,
			ToolSearchEnabled: r.ToolSearchEnabled,
			Enabled:           r.Enabled,
			CreatedAt:         r.CreatedAt,
			UpdatedAt:         r.UpdatedAt,
		})
		row.OverrideConfig = mapFromJSON(r.OverrideConfig)
		out = append(out, row)
	}
	return out, nil
}

// GetAgentToolGroups returns the agent's tool_groups and whether it was set
// (non-NULL). A NULL column (nil []byte) returns (nil, false) = load all groups;
// '[]' returns ([], true) = none; '["web"]' returns (["web"], true) = subset.
func (s *PluginStore) GetAgentToolGroups(ctx context.Context, agentID string) ([]string, bool, error) {
	b, err := s.q.GetAgentToolGroups(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, plugin.ErrAgentNotFound
		}
		return nil, false, err
	}
	if b == nil {
		return nil, false, nil // NULL → all groups
	}
	groups := sliceStringFromJSON(b)
	return groups, true, nil
}

// UpdateAgentToolGroups writes the agent's tool_groups. set=false clears to NULL
// (all groups); set=true with an empty slice writes '[]' (none); set=true with a
// non-empty slice writes the subset.
func (s *PluginStore) UpdateAgentToolGroups(ctx context.Context, agentID string, groups []string, set bool) error {
	var b []byte
	if !set {
		b = nil // NULL
	} else {
		b = jsonBytes(groups) // [] or ["web"]
	}
	return s.q.UpdateAgentToolGroups(ctx, gen.UpdateAgentToolGroupsParams{
		AgentID:    agentID,
		ToolGroups: b,
	})
}

// --- row mappers ---------------------------------------------------------

func skillRowFromGen(t gen.SkillsRegistry) plugin.SkillRow {
	return plugin.SkillRow{
		SkillID:       t.SkillID,
		Name:          t.Name,
		Description:   t.Description,
		Version:       t.Version,
		SkillSource:   t.SkillSource,
		StorageURL:    t.StorageUrl,
		StorageSize:   t.StorageSize,
		StorageSHA256: t.StorageSha256,
		License:       t.License,
		Compatibility: t.Compatibility,
		AllowedTools:  sliceStringFromJSON(t.AllowedTools),
		Enabled:       t.Enabled,
		Status:        t.Status,
		ReviewedBy:    t.ReviewedBy,
		ReviewedAt:    tsPtrTime(t.ReviewedAt),
		RejectReason:  t.RejectReason,
		CreatedBy:     t.CreatedBy,
		CreatedAt:     t.CreatedAt.Time,
		UpdatedAt:     t.UpdatedAt.Time,
	}
}

func mcpRowFromGen(t gen.McpServer) plugin.MCPServerRow {
	return plugin.MCPServerRow{
		McpServerID:       t.McpServerID,
		Name:              t.Name,
		Description:       t.Description,
		TransportType:     t.TransportType,
		Command:           t.Command,
		Args:              sliceAnyFromJSON(t.Args),
		Env:               mapFromJSON(t.Env),
		ServerURL:         t.ServerUrl,
		Headers:           mapFromJSON(t.Headers),
		OAuthConfig:       mapFromJSON(t.OauthConfig),
		CallbackEnabled:   t.CallbackEnabled,
		CallbackParam:     t.CallbackParamName,
		ToolSearchEnabled: t.ToolSearchEnabled,
		Enabled:           t.Enabled,
		Status:            t.Status,
		ReviewedBy:        t.ReviewedBy,
		ReviewedAt:        tsPtrTime(t.ReviewedAt),
		RejectReason:      t.RejectReason,
		CreatedBy:         t.CreatedBy,
		CreatedAt:         t.CreatedAt.Time,
		UpdatedAt:         t.UpdatedAt.Time,
	}
}
