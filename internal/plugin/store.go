package plugin

import (
	"context"
	"time"

	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// Skill / MCP source constants (CHECK-constrained in 0004).
const (
	SkillSourceBuiltin      = "builtin"
	SkillSourceOrganization = "organization"
	SkillSourceCustom       = "custom" // CHECK-allowed, unused in v0.1
)

// MCP transport types (CHECK-constrained in 0004).
const (
	TransportStdio          = "stdio"
	TransportSSE            = "sse"
	TransportStreamableHTTP = "streamable_http"
)

// AgentSkillLoadStrategy (CHECK-constrained in 0004).
const (
	LoadStrategyOnDemand = "on_demand"
	LoadStrategyPreload  = "preload"
)

// Error sentinels for the plugin subdomain. The JSON error body field is
// "error" (see pkg/httperr); tests assert on these codes.
var (
	ErrSkillInvalid        = httperr.New(400, "skill_invalid", "skill markdown is invalid")
	ErrSkillTooLarge       = httperr.New(413, "skill_too_large", "skill markdown exceeds 1MB")
	ErrSkillNotFound       = httperr.New(404, "skill_not_found", "skill not found")
	ErrMCPNotFound         = httperr.New(404, "mcp_not_found", "mcp server not found")
	ErrMCPInvalidTransport = httperr.New(400, "mcp_invalid_transport", "transport_type must be stdio, sse, or streamable_http")
	ErrMCPInvalidURL       = httperr.New(400, "mcp_invalid_url", "server_url is not a valid http(s) url")
	ErrResourceInUse       = httperr.New(409, "resource_in_use", "resource is referenced by agents")
	ErrToolGroupUnknown    = httperr.New(400, "tool_group_unknown", "tool group is not registered")
	// ErrAgentNotFound is returned by the worker-facing capability reads when
	// the agent row does not exist (or is soft-deleted). It is not an HTTP
	// handler error (the loader surfaces it in the run error message).
	ErrAgentNotFound = httperr.New(404, "agent_not_found", "agent not found")
)

// AgentRef is a lightweight (agent_id, name) pair for in-use error bodies.
type AgentRef struct {
	AgentID string `json:"agent_id"`
	Name    string `json:"name"`
}

// SkillRow is the domain view of a skills_registry row. JSONB columns
// (AllowedTools) are decoded to a slice; the SKILL.md content itself lives in
// the object store (StorageURL is the s3:// handle).
type SkillRow struct {
	SkillID       string
	Name          string
	Description   string
	Version       string
	SkillSource   string
	StorageURL    string
	StorageSize   *int64
	StorageSHA256 *string
	License       *string
	Compatibility *string
	AllowedTools  []string
	Enabled       bool
	CreatedBy     *string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// MCPServerRow is the domain view of an mcp_servers row. Headers/Env/Args are
// the raw JSONB-decoded maps; sensitive header fields remain encrypted
// ({_encrypted:true, value:...}) here — the loader decrypts them at
// LoadCapabilities time. OverrideConfig is populated only by
// ListEnabledMCPServersForAgent (it comes from agent_mcp_servers); other reads
// leave it nil.
type MCPServerRow struct {
	McpServerID       string
	Name              string
	Description       string
	TransportType     string
	Command           *string
	Args              []any
	Env               map[string]any
	ServerURL         *string
	Headers           map[string]any
	OAuthConfig       map[string]any
	CallbackEnabled   bool
	CallbackParam     *string
	ToolSearchEnabled bool
	Enabled           bool
	OverrideConfig    map[string]any
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// AgentMCPLink is one entry of a PUT /mcp-servers body: a server id plus an
// optional per-agent override_config.
type AgentMCPLink struct {
	McpServerID    string
	OverrideConfig map[string]any
}

// CreateSkillParams is the handler→store write payload for a skill.
type CreateSkillParams struct {
	SkillID       string
	Name          string
	Description   string
	Version       string
	SkillSource   string
	StorageURL    string
	StorageSize   *int64
	StorageSHA256 *string
	License       *string
	Compatibility *string
	AllowedTools  []string
	Enabled       bool
	CreatedBy     *string
}

// UpdateSkillParams is the handler→store patch payload. Pointer fields are
// optional; a nil pointer means "leave unchanged".
type UpdateSkillParams struct {
	Description   *string
	Version       *string
	StorageURL    *string
	StorageSize   *int64
	StorageSHA256 *string
	License       *string
	Compatibility *string
	AllowedTools  *[]string
	Enabled       *bool
}

// CreateMCPServerParams is the handler→store write payload for an MCP server.
// Headers/Env/Args are already-encrypted/marshaled-ready maps (the handler
// encrypts sensitive header fields before calling).
type CreateMCPServerParams struct {
	McpServerID       string
	Name              string
	Description       string
	TransportType     string
	Command           *string
	Args              []any
	Env               map[string]any
	ServerURL         *string
	Headers           map[string]any
	OAuthConfig       map[string]any
	CallbackEnabled   bool
	CallbackParam     *string
	ToolSearchEnabled bool
	Enabled           bool
}

// UpdateMCPServerParams is the handler→store patch payload for an MCP server.
// name is immutable (UNIQUE; rename = delete + create) so it is absent here.
type UpdateMCPServerParams struct {
	Description       *string
	TransportType     *string
	Command           *string
	Args              *[]any
	Env               *map[string]any
	ServerURL         *string
	Headers           *map[string]any
	OAuthConfig       *map[string]any
	CallbackEnabled   *bool
	CallbackParam     *string
	ToolSearchEnabled *bool
	Enabled           *bool
}

// Store is the persistence interface the plugin handler and loader depend on.
// It is defined here (the consumer) and implemented by internal/store/pg, per
// the project's "interface at the consumer" convention.
type Store interface {
	// --- Skill registry ---
	CreateSkill(ctx context.Context, p CreateSkillParams) (SkillRow, error)
	GetSkill(ctx context.Context, skillID string) (SkillRow, error)
	GetSkillByName(ctx context.Context, name string) (SkillRow, error)
	ListSkills(ctx context.Context, includeDisabled bool) ([]SkillRow, error)
	UpdateSkill(ctx context.Context, skillID string, p UpdateSkillParams) (SkillRow, error)
	DeleteSkill(ctx context.Context, skillID string) error
	CountAgentSkills(ctx context.Context, skillID string) (int64, error)
	ListAgentsUsingSkill(ctx context.Context, skillID string) ([]AgentRef, error)
	DeleteAgentSkills(ctx context.Context, skillID string) error // force-delete path

	// --- MCP registry ---
	CreateMCPServer(ctx context.Context, p CreateMCPServerParams) (MCPServerRow, error)
	GetMCPServer(ctx context.Context, mcpServerID string) (MCPServerRow, error)
	GetMCPServerByName(ctx context.Context, name string) (MCPServerRow, error)
	ListMCPServers(ctx context.Context, includeDisabled bool) ([]MCPServerRow, error)
	UpdateMCPServer(ctx context.Context, mcpServerID string, p UpdateMCPServerParams) (MCPServerRow, error)
	DeleteMCPServer(ctx context.Context, mcpServerID string) error
	CountAgentMCPServers(ctx context.Context, mcpServerID string) (int64, error)
	ListAgentsUsingMCPServer(ctx context.Context, mcpServerID string) ([]AgentRef, error)
	DeleteAgentMCPServers(ctx context.Context, mcpServerID string) error // force-delete path

	// --- Agent capability links (full-replace, transactional) ---
	// ReplaceAgentSkills atomically sets the agent's skill set (DELETE + INSERT).
	// loadStrategy defaults to on_demand for every link.
	ReplaceAgentSkills(ctx context.Context, agentID string, skillIDs []string) error
	// ReplaceAgentMCPServers atomically sets the agent's MCP links + overrides.
	ReplaceAgentMCPServers(ctx context.Context, agentID string, links []AgentMCPLink) error

	// --- Agent capability load (worker) ---
	// ListEnabledSkillsForAgent returns enabled skills linked to the agent.
	ListEnabledSkillsForAgent(ctx context.Context, agentID string) ([]SkillRow, error)
	// ListEnabledMCPServersForAgent returns enabled MCP servers + per-agent override.
	ListEnabledMCPServersForAgent(ctx context.Context, agentID string) ([]MCPServerRow, error)
	// GetAgentToolGroups returns the agent's tool_groups. nil means NULL (load all);
	// an empty slice means []; a non-empty slice means the subset.
	GetAgentToolGroups(ctx context.Context, agentID string) ([]string, bool, error)
	// UpdateAgentToolGroups writes the agent's tool_groups. set=false clears to
	// NULL (all groups); set=true with an empty slice means []; set=true with a
	// non-empty slice means the subset.
	UpdateAgentToolGroups(ctx context.Context, agentID string, groups []string, set bool) error
}
