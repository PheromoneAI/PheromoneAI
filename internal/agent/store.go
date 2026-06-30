package agent

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// AgentRow is an agents row with the joined team name and the decoded
// tool_groups three-state (ToolGroups/ToolGroupsAll). SoftDeleteAt is non-nil
// only when a tombstoned row was read via the unscoped getter. ModelName is ""
// when NULL.
type AgentRow struct {
	AgentID                string
	Name                   string
	Description            string
	Soul                   string
	Avatar                 string   // "" when NULL
	ModelName              string   // "" when NULL
	ToolGroups             []string // subset; nil when ToolGroupsAll
	ToolGroupsAll          bool     // true when the column is NULL (load all)
	ThinkingEnabled        bool
	ReasoningEffort        string
	Status                 string
	TeamID                 string
	TeamName               string
	Visibility             string
	SubagentEnabled        bool
	MaxConcurrentSubagents int32
	ExtraConfig            map[string]any
	CreatedBy              string
	CreatedAt              time.Time
	UpdatedAt              time.Time
	DeletedAt              *time.Time // nil unless read via unscoped getter
}

// CreateAgentParams carries the fields needed to insert an agent and its admin
// membership in one transaction. Defaults are applied by the handler before
// calling (visibility / thinking / reasoning / subagent / max_concurrent).
type CreateAgentParams struct {
	AgentID                string
	Name                   string
	Description            string
	Soul                   string
	Avatar                 string // "" → NULL
	ModelName              string // "" → NULL
	ToolGroups             []string
	ToolGroupsAll          bool // true → store NULL (load all)
	ThinkingEnabled        bool
	ReasoningEffort        string
	Status                 string
	TeamID                 string
	Visibility             string
	SubagentEnabled        bool
	MaxConcurrentSubagents int32
	ExtraConfig            map[string]any
	CreatedBy              string
}

// UpdateAgentParams is a partial patch applied via load-current-then-full-write.
// Pointer fields are applied only when non-nil; ToolGroupsSet distinguishes the
// three tool_groups states (false=unchanged, true=apply ToolGroups/ToolGroupsAll).
type UpdateAgentParams struct {
	Name                   *string
	Description            *string
	Soul                   *string
	Avatar                 *string // nil=unchanged; non-nil "" clears to NULL
	ModelName              *string // nil=unchanged; non-nil "" clears to NULL
	ToolGroups             []string
	ToolGroupsSet          bool // true → write ToolGroups (or NULL when ToolGroupsAll)
	ToolGroupsAll          bool
	ThinkingEnabled        *bool
	ReasoningEffort        *string
	Visibility             *string
	SubagentEnabled        *bool
	MaxConcurrentSubagents *int
	ExtraConfig            *map[string]any
}

// ListFilter carries the team-scoped list filters (status / keyword / paging).
type ListFilter struct {
	TeamID   string
	Status   string
	Q        string
	PageSize int
	Offset   int
}

// DuplicateParams carries the source agent + the new name for the duplicate
// transaction. The store copies skills / mcp links and inserts a single admin
// membership for the operator.
type DuplicateParams struct {
	SourceAgentID string
	NewAgentID    string
	NewName       string
	OperatorID    string
}

// ImportParams carries the resolved import: a fully-built CreateAgentParams plus
// the resolved skill/mcp ids to link (the handler resolves names → ids before
// calling, so the store just inserts + links in one tx).
type ImportParams struct {
	Create   CreateAgentParams
	SkillIDs []string
	MCPIIDs  []string // mcp_server_ids
}

// ModelRef is the portable (provider, model_name) pair used by export.
type ModelRef struct {
	Provider  string
	ModelName string
}

// SkillRef is the (name, version) pair used by export.
type SkillRef struct {
	Name    string
	Version string
}

// MCPRef is the name used by export.
type MCPRef struct {
	Name string
}

// AgentExportData is the store-assembled export payload (the handler stamps
// ExportedAt and serializes it). References are name/version (portable).
type AgentExportData struct {
	Name                   string
	Soul                   string
	Model                  *ModelRef
	ToolGroups             []string
	ToolGroupsAll          bool
	Skills                 []SkillRef
	MCPServers             []MCPRef
	ThinkingEnabled        bool
	ReasoningEffort        string
	SubagentEnabled        bool
	MaxConcurrentSubagents int32
	ExtraConfig            map[string]any
}

// Store is the persistence interface for the agent subdomain, defined here at
// the consumer and implemented by internal/store/pg. Mutations that span the
// agents + agent_members + link tables run in a single transaction so a partial
// failure never leaves an agent without its admin membership or links.
type Store interface {
	// CreateAgentWithAdmin inserts the agent and an admin agent_members row for
	// the creator in one transaction (spec: Agent 创建 Handler 事务).
	CreateAgentWithAdmin(ctx context.Context, p CreateAgentParams) (AgentRow, error)
	// GetAgentByTeamAndName returns the live agent by team + name, or
	// ErrAgentNotFound.
	GetAgentByTeamAndName(ctx context.Context, teamID, name string) (AgentRow, error)
	// GetAgentByID returns the agent by id (unscoped: tombstoned rows are
	// returned too, for the admin restore path), or ErrAgentNotFound.
	GetAgentByID(ctx context.Context, agentID string) (AgentRow, error)
	// ListAgentsByTeam returns a filtered page + total for a team.
	ListAgentsByTeam(ctx context.Context, f ListFilter) ([]AgentRow, int64, error)
	// ListPublicAgents returns the platform public catalog (optionally one team).
	ListPublicAgents(ctx context.Context, teamIDFilter string, pageSize, offset int) ([]AgentRow, error)
	// UpdateAgent applies a partial patch and returns the updated row.
	UpdateAgent(ctx context.Context, agentID string, p UpdateAgentParams) (AgentRow, error)
	// UpdateStatus moves the agent through the lifecycle.
	UpdateStatus(ctx context.Context, agentID, status string) error
	// UpdateStatusTx is the transaction-scoped variant of UpdateStatus, for
	// callers that need the status move to commit atomically with related
	// writes (e.g. publish + first-publish credentials). The tx is opened by
	// RunInTx and shared with the credentials hook.
	UpdateStatusTx(ctx context.Context, tx pgx.Tx, agentID, status string) error
	// RunInTx runs fn inside a single PostgreSQL transaction; fn receives the
	// tx so it can run multiple operations atomically (publish status move +
	// credential mint). A non-nil error from fn (or a panic) rolls back.
	RunInTx(ctx context.Context, fn func(tx pgx.Tx) error) error
	// SoftDelete tombstones the agent (deleted_at = NOW()).
	SoftDelete(ctx context.Context, agentID string) error
	// Duplicate clones the agent + skill/mcp links in one tx; returns the new row.
	Duplicate(ctx context.Context, p DuplicateParams) (AgentRow, error)
	// BuildExport assembles the portable export payload for an agent.
	BuildExport(ctx context.Context, agentID string) (AgentExportData, error)
	// ListSkillRefs returns the (name, version) of every skill bound to the
	// agent, for AgentResponse echo. Order matches agent_skills.created_at.
	ListSkillRefs(ctx context.Context, agentID string) ([]SkillRef, error)
	// ListMCPRefs returns the name of every MCP server bound to the agent, for
	// AgentResponse echo. Order matches agent_mcp_servers.created_at.
	ListMCPRefs(ctx context.Context, agentID string) ([]MCPRef, error)
	// Import inserts an agent from an export (resolved refs) in one tx.
	Import(ctx context.Context, p ImportParams) (AgentRow, error)

	// --- import/publish validation (cross-table lookups) ---

	// ResolveSkillByName returns the id of the team-reachable enabled skill by
	// name, or ErrSkillNotFound. Skills are global (not team-scoped), so
	// teamID is informational (reserved for future org-scoped skills).
	ResolveSkillByName(ctx context.Context, name string) (string, error)
	// ResolveMCPByName returns the id of the enabled MCP server by name, or
	// ErrMCPNotFound.
	ResolveMCPByName(ctx context.Context, name string) (string, error)
	// ResolveTeamModelByProviderName returns the id of the team's enabled model
	// matching the portable (provider, model_name) pair, or ErrModelNotMatched.
	ResolveTeamModelByProviderName(ctx context.Context, teamID, provider, modelName string) (string, error)
	// TeamModelExists reports whether the team's model id exists and is enabled.
	// Used by publish to validate agents.model_name (a team_models.id).
	TeamModelExists(ctx context.Context, teamID, modelID string) (bool, error)
}

// CredentialsHook generates the AK/SK + default Bearer Token on first publish.
// It is implemented by the add-agent-credentials proposal; this proposal holds
// the interface so publish compiles against a nil-safe stub (design: hook 调用
// 顺序). OnFirstPublish runs INSIDE the publish transaction (the caller passes
// the tx) so a failure rolls back the status move; it returns the plaintext
// secret_key + bearer token for the display_once response.
type CredentialsHook interface {
	// OnFirstPublish is invoked when an agent transitions to published for the
	// first time (no aksk row exists yet). It MUST persist credentials against
	// the agent using tx (so they commit/rollback with the status move) and
	// return the plaintext values to show once. A noop returns empty values,
	// leaving the response without secret fields.
	OnFirstPublish(ctx context.Context, tx pgx.Tx, agentID string) (secretKey, bearerToken string, err error)
}

// noopCredentialsHook is the zero implementation used until
// add-agent-credentials lands. It returns empty values so the publish response
// carries no secret fields (the agent still publishes; credentials are added
// later by the credentials proposal's real hook).
type noopCredentialsHook struct{}

func (noopCredentialsHook) OnFirstPublish(context.Context, pgx.Tx, string) (string, string, error) {
	return "", "", nil
}

// NoopCredentialsHook is the package-level nil-safe hook.
var NoopCredentialsHook CredentialsHook = noopCredentialsHook{}
