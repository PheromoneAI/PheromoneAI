package agent

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Field-length / value bounds matching the 0004 agents columns.
const (
	NameMaxLen             = 128 // agents.name VARCHAR(128)
	AvatarMaxLen           = 512 // agents.avatar VARCHAR(512)
	ModelNameMaxLen        = 128 // agents.model_name VARCHAR(128)
	AgentIDPrefix          = "agent-"
	ExportSchemaVersion    = "v0.1"
	MaxConcurrentSubagents = 64 // sanity ceiling; column is INTEGER

	VisibilityPrivate = "private"
	VisibilityPublic  = "public"

	ReasoningLow    = "low"
	ReasoningMedium = "medium"
	ReasoningHigh   = "high"
)

// Default values applied on create when the request omits a field (spec:
// 默认值填充). Mirrored by the 0004 column DEFAULTs as a backstop.
const (
	DefaultVisibility             = VisibilityPrivate
	DefaultThinkingEnabled        = true
	DefaultReasoningEffort        = ReasoningMedium
	DefaultSubagentEnabled        = true
	DefaultMaxConcurrentSubagents = 3
)

// validVisibilities / validReasoning mirror the agents CHECK constraints so a
// stray body value never reaches the DB (which would surface as a 500).
var (
	validVisibilities = map[string]bool{VisibilityPrivate: true, VisibilityPublic: true}
	validReasoning    = map[string]bool{ReasoningLow: true, ReasoningMedium: true, ReasoningHigh: true}

	// ErrInvalidAvatarURL mirrors the team-package sentinel so the agent
	// package stays decoupled yet produces the same code/message. Reusing a
	// single var (instead of httperr.New per call) keeps the DRY style.
	// Keep avatar validation in sync with internal/team/types.go and internal/auth/handler.go.
	ErrInvalidAvatarURL = httperr.New(400, "invalid_avatar_url", "avatar must be empty, an http(s) URL, or start with /api/uploads/")
)

// CreateAgentRequest is the body for POST /api/teams/{tid}/agents. Only name is
// required; every other field has a default. tool_groups/extra_config are
// JSON-shaped; tool_groups is tri-state via *[]string (nil = inherit "all").
type CreateAgentRequest struct {
	Name                   string         `json:"name"`
	Description            string         `json:"description"`
	Soul                   string         `json:"soul"`
	Avatar                 string         `json:"avatar"`
	Visibility             string         `json:"visibility"`
	ModelName              string         `json:"model_name"`
	ToolGroups             *[]string      `json:"tool_groups"`
	ThinkingEnabled        *bool          `json:"thinking_enabled"`
	ReasoningEffort        string         `json:"reasoning_effort"`
	SubagentEnabled        *bool          `json:"subagent_enabled"`
	MaxConcurrentSubagents *int           `json:"max_concurrent_subagents"`
	ExtraConfig            map[string]any `json:"extra_config"`
}

// UpdateAgentRequest is the body for PATCH /api/agents/{name}. All fields
// optional; only provided (non-nil) values are applied. Pointer fields give
// tri-state (set / clear / leave). The forbidden fields agent_id / team_id /
// status / created_by / deleted_at are ignored when present (spec: PATCH 字段
// 白名单).
type UpdateAgentRequest struct {
	Name                   *string         `json:"name"`
	Description            *string         `json:"description"`
	Soul                   *string         `json:"soul"`
	Avatar                 *string         `json:"avatar"`
	Visibility             *string         `json:"visibility"`
	ModelName              *string         `json:"model_name"`
	ToolGroups             *[]string       `json:"tool_groups"`
	ThinkingEnabled        *bool           `json:"thinking_enabled"`
	ReasoningEffort        *string         `json:"reasoning_effort"`
	SubagentEnabled        *bool           `json:"subagent_enabled"`
	MaxConcurrentSubagents *int            `json:"max_concurrent_subagents"`
	ExtraConfig            *map[string]any `json:"extra_config"`
}

// AgentResponse is the canonical Agent representation returned by every admin
// endpoint (spec: AgentResponse 字段约定). model_name_display is a friendly
// label joined from team_models ("" when no model). On first publish the
// lifecycle handler attaches SecretKey / DefaultBearerToken / DisplayOnce.
type AgentResponse struct {
	AgentID                string         `json:"agent_id"`
	Name                   string         `json:"name"`
	Description            string         `json:"description"`
	Soul                   string         `json:"soul"`
	Avatar                 string         `json:"avatar"`
	ModelName              string         `json:"model_name"`
	ModelNameDisplay       string         `json:"model_name_display"`
	ToolGroups             []string       `json:"tool_groups"`
	ToolGroupsAll          bool           `json:"tool_groups_all"`
	ThinkingEnabled        bool           `json:"thinking_enabled"`
	ReasoningEffort        string         `json:"reasoning_effort"`
	Status                 string         `json:"status"`
	TeamID                 string         `json:"team_id"`
	TeamName               string         `json:"team_name"`
	Visibility             string         `json:"visibility"`
	SubagentEnabled        bool           `json:"subagent_enabled"`
	MaxConcurrentSubagents int            `json:"max_concurrent_subagents"`
	ExtraConfig            map[string]any `json:"extra_config"`
	// Skills / MCPServers are the agent's bound capability refs (name+version /
	// name), echoed back so the Web ConfigTab can pre-fill selections. Populated
	// by the detail handler via ListSkillRefs/ListMCPRefs; empty on list/create.
	Skills     []SkillRef `json:"skills"`
	MCPServers []MCPRef   `json:"mcp_servers"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  string     `json:"created_at"`
	UpdatedAt  string     `json:"updated_at"`
	// CurrentUserRole is the calling user's agent role (admin/write/read), or
	// "admin" when the caller is the Team Owner (owner short-circuit). Platform
	// admins also resolve to "admin". Empty when the caller has no membership
	// (rare — RequireAgentRole would have 403'd first). Populated by the
	// detail/list handlers so the Web can hide Tabs by RBAC (add-web-agent-detail-tabs).
	CurrentUserRole string `json:"current_user_role,omitempty"`

	// First-publish-only fields (display_once=true). Empty on every other
	// response; populated by the lifecycle handler via the credentials hook.
	SecretKey          string `json:"secret_key,omitempty"`
	DefaultBearerToken string `json:"default_bearer_token,omitempty"`
	DisplayOnce        bool   `json:"display_once,omitempty"`
}

// PublicAgentResponse is the trimmed view returned by GET /api/agents/public —
// no SOUL / model_name / extra_config to avoid leaking configuration (spec:
// 跨 Team 公开 Agent 视图).
type PublicAgentResponse struct {
	AgentID     string `json:"agent_id"`
	Name        string `json:"name"`
	TeamID      string `json:"team_id"`
	TeamName    string `json:"team_name"`
	Description string `json:"description"`
	Avatar      string `json:"avatar"`
	UpdatedAt   string `json:"updated_at"`
}

// ListAgentsRequest carries the list filters parsed from query params.
type ListAgentsRequest struct {
	Status   string
	Q        string
	Page     int
	PageSize int
}

// AgentListResponse wraps a page of agents with a total for pagination.
type AgentListResponse struct {
	Items    []AgentResponse `json:"items"`
	Total    int64           `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
}

// PublicAgentListResponse wraps a page of public agents (no total pagination
// field for v0.1 — public browsing returns a flat list).
type PublicAgentListResponse struct {
	Items []PublicAgentResponse `json:"items"`
}

// DuplicateRequest is the body for POST /api/agents/{name}/duplicate. NewName
// is required and must be unique within the team. TargetTeamID, when present
// and different from the source team, yields 501 (v0.1).
type DuplicateRequest struct {
	NewName      string `json:"new_name"`
	TargetTeamID string `json:"target_team_id"`
}

// AgentExport is the JSON shape written by GET /api/agents/{name}/export and
// consumed by POST /api/teams/{tid}/agents/import. References use name+version
// (not ids) so an export is portable across environments (spec: 导入导出协议).
type AgentExport struct {
	SchemaVersion          string             `json:"schema_version"`
	Name                   string             `json:"name"`
	Soul                   string             `json:"soul"`
	Model                  AgentExportModel   `json:"model"`
	ToolGroups             []string           `json:"tool_groups"`
	Skills                 []AgentExportSkill `json:"skills"`
	MCPServers             []AgentExportMCP   `json:"mcp_servers"`
	ThinkingEnabled        bool               `json:"thinking_enabled"`
	ReasoningEffort        string             `json:"reasoning_effort"`
	SubagentEnabled        bool               `json:"subagent_enabled"`
	MaxConcurrentSubagents int                `json:"max_concurrent_subagents"`
	ExtraConfig            map[string]any     `json:"extra_config"`
	ExportedAt             string             `json:"exported_at"`
}

// AgentExportModel identifies a model by provider+model_name (portable).
type AgentExportModel struct {
	Provider  string `json:"provider"`
	ModelName string `json:"model_name"`
}

// AgentExportSkill identifies a skill by name+version.
type AgentExportSkill struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// AgentExportMCP identifies an MCP server by name.
type AgentExportMCP struct {
	Name string `json:"name"`
}

// ValidateName checks that an agent name is 1..NameMaxLen runes and contains no
// Unicode control characters (spec: name 非法). Empty, over-long, or
// control-char names all yield ErrInvalidAgentName.
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidAgentName
	}
	if len([]rune(name)) > NameMaxLen {
		return ErrInvalidAgentName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrInvalidAgentName
		}
	}
	return nil
}

// ValidateAvatar checks that an avatar is empty (allowed), an http(s) URL, or a
// relative path beginning with /api/uploads/ (served by the avatar upload
// endpoint), all within the column length. Paths under /api/uploads/ must not
// contain ".." to reject traversal-encoded dirty data early.
// Keep avatar validation in sync with internal/team/types.go and internal/auth/handler.go.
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

// IsValidVisibility reports whether v is a recognized visibility value.
func IsValidVisibility(v string) bool { return validVisibilities[v] }

// IsValidReasoning reports whether r is a recognized reasoning_effort value.
func IsValidReasoning(r string) bool { return validReasoning[r] }
