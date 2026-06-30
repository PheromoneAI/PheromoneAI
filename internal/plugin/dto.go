package plugin

import "time"

// Validation constants (mirrors the column widths in 0004).
const (
	SkillNameMaxLen    = 64  // skills_registry.name VARCHAR(64)
	MCPNameMaxLen      = 128 // mcp_servers.name VARCHAR(128)
	SkillMaxBytes      = 1 << 20
	SkillVersionMaxLen = 16
	SkillIDPrefix      = "skl-"
	MCPServerIDPrefix  = "mcp-"

	// EncryptedHeadersWhitelist is the set of MCP header field names whose
	// values are encrypted at write time (case-insensitive match). Other headers
	// are stored plaintext so DB debugging stays readable.
	EncryptedHeadersWhitelist = "Authorization,X-API-Key,X-Auth-Token,Cookie"

	// EncryptedMarker is the JSON key marking a header value as encrypted.
	EncryptedMarker = "_encrypted"
)

// --- Skill DTOs ----------------------------------------------------------

// SkillResponse is the GET/POST/PUT skill response (metadata only; the detail
// endpoint adds Content).
type SkillResponse struct {
	SkillID       string   `json:"skill_id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Version       string   `json:"version"`
	Source        string   `json:"source"`
	StorageSize   *int64   `json:"storage_size,omitempty"`
	StorageSHA256 *string  `json:"storage_sha256,omitempty"`
	License       *string  `json:"license,omitempty"`
	Compatibility *string  `json:"compatibility,omitempty"`
	AllowedTools  []string `json:"allowed_tools"`
	Enabled       bool     `json:"enabled"`
	Status        string   `json:"status"`
	ReviewedAt    string   `json:"reviewed_at,omitempty"`
	RejectReason  *string  `json:"reject_reason,omitempty"`
	CreatedBy     *string  `json:"created_by,omitempty"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

// SkillDetailResponse extends SkillResponse with the SKILL.md content (fetched
// from the object store).
type SkillDetailResponse struct {
	SkillResponse
	Content string `json:"content"`
}

// CreateSkillResponse is the POST skill response.
type CreateSkillResponse struct {
	SkillID string `json:"skill_id"`
}

// --- MCP DTOs ------------------------------------------------------------

// MCPServerResponse is the GET/POST/PUT MCP response. Sensitive header values
// are stripped (never echoed back as ciphertext or plaintext).
type MCPServerResponse struct {
	McpServerID       string         `json:"mcp_server_id"`
	Name              string         `json:"name"`
	Description       string         `json:"description"`
	TransportType     string         `json:"transport_type"`
	Command           *string        `json:"command,omitempty"`
	Args              []any          `json:"args"`
	Env               map[string]any `json:"env"`
	ServerURL         *string        `json:"server_url,omitempty"`
	Headers           map[string]any `json:"headers"`
	CallbackEnabled   bool           `json:"callback_enabled"`
	CallbackParam     *string        `json:"callback_param_name,omitempty"`
	ToolSearchEnabled bool           `json:"tool_search_enabled"`
	Enabled           bool           `json:"enabled"`
	Status            string         `json:"status"`
	ReviewedAt        string         `json:"reviewed_at,omitempty"`
	RejectReason      *string        `json:"reject_reason,omitempty"`
	CreatedBy         *string        `json:"created_by,omitempty"`
	CreatedAt         string         `json:"created_at"`
	UpdatedAt         string         `json:"updated_at"`
}

// MCPServerFullResponse is the admin-only GET /api/admin/mcp-servers/:id/full
// response: same as MCPServerResponse but with decrypted (plaintext) sensitive
// headers, so an admin reviewing a pending MCP server can see the full config.
type MCPServerFullResponse struct {
	MCPServerResponse
	// HeadersFull carries the decrypted sensitive header values (keyed the same
	// as Headers). Empty when there are no sensitive headers.
	HeadersFull map[string]any `json:"headers_full,omitempty"`
}

// ReviewRequest is the POST /api/admin/{skills,mcp-servers}/:id/review body.
// Action is "approve" (→published) or "reject" (→rejected, reason optional).
type ReviewRequest struct {
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

// VisibilityRequest is the PATCH /api/admin/{skills,mcp-servers}/:id/visibility
// body. Enabled=false takes the item down (hidden from hub, not loadable);
// Enabled=true puts it back.
type VisibilityRequest struct {
	Enabled bool `json:"enabled"`
}

// CreateMCPServerRequest is the POST/PUT MCP body.
type CreateMCPServerRequest struct {
	Name              string         `json:"name"`
	Description       string         `json:"description"`
	TransportType     string         `json:"transport_type"`
	Command           *string        `json:"command,omitempty"`
	Args              []any          `json:"args"`
	Env               map[string]any `json:"env"`
	ServerURL         *string        `json:"server_url,omitempty"`
	Headers           map[string]any `json:"headers"`
	CallbackEnabled   bool           `json:"callback_enabled"`
	CallbackParamName *string        `json:"callback_param_name,omitempty"`
	ToolSearchEnabled bool           `json:"tool_search_enabled"`
	Enabled           *bool          `json:"enabled,omitempty"`
}

// CreateMCPServerResponse is the POST MCP response.
type CreateMCPServerResponse struct {
	McpServerID string `json:"mcp_server_id"`
}

// --- Agent capability link DTOs -----------------------------------------

// PutAgentSkillsRequest is the PUT /agents/:name/skills body: a full skill set.
type PutAgentSkillsRequest []string

// PutAgentMCPServerItem is one entry of the PUT /mcp-servers body.
type PutAgentMCPServerItem struct {
	McpServerID    string         `json:"mcp_server_id"`
	OverrideConfig map[string]any `json:"override_config,omitempty"`
}

// PutAgentMCPServersRequest is the PUT /agents/:name/mcp-servers body.
type PutAgentMCPServersRequest []PutAgentMCPServerItem

// PatchAgentToolGroupsRequest is the PATCH /tool-groups body. ToolGroups is a
// pointer so nil (omitted) = clear to NULL (all groups), an empty array = none,
// a non-empty array = the subset.
type PatchAgentToolGroupsRequest struct {
	ToolGroups *[]string `json:"tool_groups"`
}

// --- Worker capability load DTOs ----------------------------------------

// SkillBundle is one loaded skill: its metadata + the fetched SKILL.md content.
type SkillBundle struct {
	SkillRow
	Content string
}

// MCPServerCfg is one loaded MCP server with decrypted headers and the merged
// override_config. This is the shape the eino MCP client consumes.
type MCPServerCfg struct {
	MCPServerRow
	OverrideConfig map[string]any
}

// AgentCapabilities is the LoadCapabilities result: the tool groups, skills
// (with content), and MCP servers (with decrypted headers) an agent can use.
type AgentCapabilities struct {
	ToolGroups []ToolGroup
	Skills     []SkillBundle
	MCPServers []MCPServerCfg
	LoadedAt   time.Time
}
