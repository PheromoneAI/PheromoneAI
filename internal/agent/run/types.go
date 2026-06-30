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

	// Quota pre-allocation, set by the gateway QuotaMiddleware (read from the gin
	// context). Nil/empty when the route did not pass through QuotaMiddleware
	// (sandbox/join) or the middleware fail-open'd. The Creator copies these into
	// metadata_json so the Worker reconciler can correct the pre-allocation.
	TokenPreallocated   *int64
	QuotaWindow         string
	QuotaCaller         string
	QuotaWarnDimensions []string

	// Resolved by Creator (do not set from the handler):
	RunID        string
	InputJSON    []byte
	MetadataJSON []byte
}

// WithQuota sets the quota pre-allocation fields (from the gateway
// QuotaMiddleware's context) and returns the receiver for chaining. Zero values
// are written through (nil token / empty strings / nil warn) — the Creator's
// metadata marshaling omits them.
func (in CreateRunInput) WithQuota(tokenPre *int64, window, caller string, warn []string) CreateRunInput {
	in.TokenPreallocated = tokenPre
	in.QuotaWindow = window
	in.QuotaCaller = caller
	in.QuotaWarnDimensions = warn
	return in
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
	// Quota fields are set by the gateway QuotaMiddleware (server-generated from
	// the gin context, never from the client body). The Worker reconciler reads
	// token_preallocated + quota_window to correct the pre-allocation; sandbox /
	// eval runs leave them unset (those routes bypass QuotaMiddleware).
	TokenPreallocated   *int64   `json:"token_preallocated,omitempty"`
	QuotaWindow         string   `json:"quota_window,omitempty"`
	QuotaCaller         string   `json:"caller_id,omitempty"`
	QuotaWarnDimensions []string `json:"quota_warn_dimensions,omitempty"`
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

// CallbackRunRef is the (run_id, status) pair returned by FindRunByToolCallID —
// enough for the callback handler to decide 409 inflight vs 200 already
// processed without loading the full row.
type CallbackRunRef struct {
	RunID  string
	Status string
}

// InjectRunInput is the callback handler's request to insert an inject run.
// The Creator fills RunID; the rest is resolved by the handler. ThreadID is the
// ORIGINAL run's thread (reused so eino Resume lands on the prior checkpoint).
// AgentID is the original run's agent (resolved via GetRunAgentID). Priority is
// 10 so the Worker's priority-DESC queue scan claims the inject run before
// ordinary (priority=0) runs. InputJSON is the external_event SystemMessage;
// MetadataJSON carries source="external_event" + the binding fields.
type InjectRunInput struct {
	RunID        string // resolved by Creator (do not set from the handler)
	ThreadID     string
	AgentID      string
	InputJSON    []byte
	MetadataJSON []byte
	Priority     int32
}

// InjectRunStatus is the bare status + output/error read for the wait=true poll.
// Output is the raw JSONB (nil unless status=success); ErrorMessage is empty
// unless the run failed.
type InjectRunStatus struct {
	Status       string
	Output       json.RawMessage
	ErrorMessage string
}

// CallbackStore is the async-MCP-callback persistence surface, defined here at
// the consumer and implemented by internal/store/pg.RunStore (which also
// satisfies Store and CancelStore). It is separate from Store so the read-only
// external API surface is not polluted by inject-run writes — same rationale as
// CancelStore. FindRunByToolCallID backs dedup (statuses=[pending,running] →
// 409) and already-processed idempotency (statuses=[success] → 200);
// InsertInjectRun writes the priority=10 pending row (translating a concurrent
// unique-index violation to ErrCallbackAlreadyInflight); GetInjectRunStatus
// backs the wait=true poll.
type CallbackStore interface {
	// FindRunByToolCallID looks up a run by (thread_id, tool_call_id) within the
	// given statuses. Returns the run_id + status on a hit; ErrRunNotFound when
	// no row matches (the caller treats "not found" as "no inflight/processed
	// run for this tool_call" — proceed to insert).
	FindRunByToolCallID(ctx context.Context, threadID, toolCallID string, statuses []string) (CallbackRunRef, error)
	// InsertInjectRun inserts a pending inject run at elevated priority. The
	// caller has already generated run_id + JSONB payloads. On a concurrent
	// insert for the same (thread_id, tool_call_id) it returns
	// ErrCallbackAlreadyInflight (unique-index 23505).
	InsertInjectRun(ctx context.Context, in InjectRunInput) (RunResult, error)
	// GetInjectRunStatus reads the bare status (+ output/error) for the wait
	// poll. ErrRunNotFound when the run is gone.
	GetInjectRunStatus(ctx context.Context, runID string) (InjectRunStatus, error)
}

// --- Admin run history (add-web-agent-detail-tabs) -----------------------

// RunListFilter carries the LogsTab query filters. Status/Source are empty when
// unfiltered (the SQL uses ($n::text = ” OR col = $n) so empty = no filter).
type RunListFilter struct {
	AgentID  string
	Status   string
	Source   string
	PageSize int
	Offset   int
}

// RunListItem is one row of the LogsTab table. The fields mirror the
// ListRunsByAgentRow projection (run_id/source/status/duration/tokens/caller).
type RunListItem struct {
	RunID          string
	AgentID        string
	ThreadID       string
	Status         string
	Source         string
	CallerAgentID  string
	OperatorUserID string
	DurationMs     int64
	InputTokens    int32
	OutputTokens   int32
	TotalTokens    int32
	ErrorMessage   string
	CreatedAt      time.Time
	CompletedAt    *time.Time
}

// RunEventRecord is one entry of the run_events stream (RunDetailDrawer 事件流).
// Payload is the raw JSONB payload (the drawer renders it pretty-printed).
type RunEventRecord struct {
	EventID   string
	RunID     string
	EventType string
	Payload   json.RawMessage
	Seq       int64
	CreatedAt time.Time
}

// RunDetail is the full run row for the detail drawer (input/output/metadata
// + the event stream). Input/Output/Metadata are raw JSONB; the handler
// surfaces them as json.RawMessage so the frontend can render/markdown them.
type RunDetail struct {
	RunID        string
	AgentID      string
	ThreadID     string
	Status       string
	Source       string
	Input        json.RawMessage
	Output       json.RawMessage
	Metadata     json.RawMessage
	DurationMs   int64
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	ErrorMessage string
	CreatedAt    time.Time
	CompletedAt  *time.Time
	Events       []RunEventRecord
}

// AdminRunStore is the read-only run history surface for the Web LogsTab,
// defined here at the consumer and implemented by internal/store/pg.RunStore.
// It is separate from Store (the external API read surface) so the gateway
// path is not polluted by the admin list/detail queries. All reads are scoped
// by agentID (assistant_id) so a caller cannot enumerate another agent's runs.
type AdminRunStore interface {
	// ListRuns returns a page of runs for an agent, newest first, with the
	// total count (for pagination). Status/Source empty = no filter.
	ListRuns(ctx context.Context, f RunListFilter) (items []RunListItem, total int64, err error)
	// GetRunDetail returns the full run row + event stream for the detail
	// drawer. ErrRunNotFound when the run does not exist or belongs to another
	// agent (scoped read, no enumeration leak).
	GetRunDetail(ctx context.Context, agentID, runID string) (RunDetail, error)
}
