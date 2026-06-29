package run

import (
	"context"
	"encoding/json"
	"time"
)

// Message is the minimal external-API message shape. eino is not yet a
// dependency (Phase 6), so schema.Message is unavailable; this struct is the
// JSONB payload stored in runs.input. The Phase 6 worker adapter converts
// these to eino schema.Message. Role follows the OpenAI convention
// (system/user/assistant/tool); Content is the text body.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CreateRunInput is the handler-facing request: the original message array and
// request/context metadata. ThreadID is optional (empty → generated). The
// Creator fills RunID + the JSONB []byte fields before handing the resolved
// row to the Store, so the Store just writes.
type CreateRunInput struct {
	AgentID    string
	ThreadID   string // empty → "external-{agentID}-{base62}"
	Input      []Message
	Source     string // "api" for the external API
	ClientIP   string
	ClientUA   string
	AuthMethod string // "bearer" | "hmac"

	// Sandbox marks a Web-sandbox run. When true the Creator sets source=sandbox
	// and adds sandbox:true + operator_user_id to metadata_json (the Worker reads
	// metadata.sandbox to skip the published-state check). OperatorUserID is the
	// B-side user driving the sandbox (empty when not a sandbox run).
	Sandbox        bool
	OperatorUserID string

	// Resolved by Creator (do not set from the handler):
	RunID        string
	InputJSON    []byte
	MetadataJSON []byte
}

// RunResult is the run row projected for GET /runs/:rid and the wait terminal
// response. Nullable DB columns become pointers / empty values so the JSON
// omits them when absent. Output is the raw JSONB (nil unless status=success).
type RunResult struct {
	RunID        string          `json:"run_id"`
	AgentID      string          `json:"agent_id"`
	ThreadID     string          `json:"thread_id"`
	Status       string          `json:"status"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	CompletedAt  *time.Time      `json:"completed_at,omitempty"`
	Output       json.RawMessage `json:"output,omitempty"`
	InputTokens  int32           `json:"input_tokens"`
	OutputTokens int32           `json:"output_tokens"`
	TotalTokens  int32           `json:"total_tokens"`
	ErrorMessage string          `json:"error_message,omitempty"`
}

// metadataJSON is the server-generated runs.metadata_json payload. The fields
// are sourced from the request/context, never from the client body, so a
// caller cannot spoof source/client_ip. Sandbox + OperatorUserID are set only
// for sandbox runs (the Worker reads metadata.sandbox to bypass the
// published-state check).
type metadataJSON struct {
	Source         string `json:"source"`
	Sandbox        bool   `json:"sandbox,omitempty"`
	OperatorUserID string `json:"operator_user_id,omitempty"`
	ClientIP       string `json:"client_ip"`
	ClientUA       string `json:"client_ua"`
	AuthMethod     string `json:"auth_method,omitempty"`
}

// Store is the persistence interface for the run subdomain, defined here at
// the consumer and implemented by internal/store/pg. CreateRun inserts a
// pending row; GetRun returns the scoped full row; GetRunStatus returns the
// bare status for the wait poll; GetRunAgentID resolves a run to its agent
// (unscoped) for the join endpoint's RBAC check.
type Store interface {
	CreateRun(ctx context.Context, in CreateRunInput) (RunResult, error)
	GetRun(ctx context.Context, agentID, runID string) (RunResult, error)
	GetRunStatus(ctx context.Context, agentID, runID string) (string, error)
	GetRunAgentID(ctx context.Context, runID string) (string, error)
}

// CancelStore is the cancel-path persistence surface, defined here at the
// consumer and implemented by internal/store/pg.RunStore (which also satisfies
// Store). It is separate from Store so the read-only external API surface is not
// polluted by cancel writes. MarkRunInterrupted flips a pending/running run to
// 'interrupted'; GetRunStatusByID disambiguates a 0-row mark (interrupted vs
// terminal); CheckRunOwner verifies the run belongs to the calling agent for the
// external cancel endpoint.
type CancelStore interface {
	// MarkRunInterrupted moves a pending/running run to 'interrupted' and stamps
	// abort_action into metadata_json. Returns the run on a hit; ErrRunNotFound
	// when the run does not exist OR was already interrupted/terminal (the caller
	// then reads GetRunStatusByID to tell idempotent-interrupted from terminal).
	MarkRunInterrupted(ctx context.Context, runID, action string) (RunResult, error)
	// GetRunStatusByID reads the bare status by run_id (unscoped; the cancel path
	// has already verified ownership). ErrRunNotFound when the run is gone.
	GetRunStatusByID(ctx context.Context, runID string) (string, error)
	// CheckRunOwner confirms run_id belongs to agentID. Returns nil on a match,
	// ErrRunNotFound otherwise (no enumeration leak — same as a missing run).
	CheckRunOwner(ctx context.Context, runID, agentID string) error
}
