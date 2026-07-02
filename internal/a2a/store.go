package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// DiscoveredAgent is one entry in the discover_agents result: the agent id +
// name + description + its Agent Card JSONB (already built/persisted). The
// caller (the tool) returns the card; name/description are echoed for the
// no-card-yet fallback.
type DiscoveredAgent struct {
	AgentID string          `json:"agent_id"`
	Name    string          `json:"name"`
	Label   string          `json:"label"`
	Card    json.RawMessage `json:"card,omitempty"`
}

// DiscoverFilter is the discover_agents / GET /a2a/agents query. Empty skill /
// keyword mean "no filter". CallerAgentID / CallerTeamID drive the visibility
// rule (empty CallerTeamID → public-only).
type DiscoverFilter struct {
	CallerAgentID string
	CallerTeamID  string
	Skill         string
	Keyword       string
}

// DiscoverStore is the agent-catalog read surface (discover_agents tool +
// GET /a2a/agents). Implemented by internal/store/pg.AgentStore.
type DiscoverStore interface {
	DiscoverAgents(ctx context.Context, f DiscoverFilter) ([]DiscoveredAgent, error)
}

// AgentCardRow is the .well-known endpoint's read: the card JSONB + the
// visibility/team fields the handler needs to enforce access. DeletedAt is
// non-nil for a soft-deleted agent (handler returns 404).
type AgentCardRow struct {
	AgentID    string
	Card       json.RawMessage
	Visibility string
	TeamID     string
	Status     string
	DeletedAt  *string // non-nil (ISO timestamp) when soft-deleted
}

// CardEndpointStore is the .well-known read + agent_card write surface. It
// composes CardStore (BuildAgentCard reads) with the .well-known read +
// UpdateAgentCard write. Implemented by internal/store/pg.AgentStore.
type CardEndpointStore interface {
	CardStore
	GetAgentForCard(ctx context.Context, agentID string) (AgentCardRow, error)
	UpdateAgentCard(ctx context.Context, agentID string, card json.RawMessage) error
}

// A2ATaskInput is the /a2a/tasks/send request resolved by the handler before the
// store inserts the run. CallerAgentID is "" for a direct user JWT call.
// CallerRunID is the caller's run_id (from the Service Token's binding, when
// the a2a_call tool carried it). SessionID == ThreadID (a2a_session_id IS
// thread_id). WaitMode false → async external_event callback.
type A2ATaskInput struct {
	RunID         string
	ThreadID      string
	TargetAgentID string
	Input         []byte
	MetadataJSON  []byte
	CallerAgentID string
	CallerRunID   string
	SessionID     string
	WaitMode      bool
}

// A2ATask is the /a2a/tasks/get response projection: status + output/error +
// the target agent id. Output is the raw JSONB (nil unless success).
type A2ATask struct {
	RunID        string
	Status       string
	Output       json.RawMessage
	ErrorMessage string
	AgentID      string
}

// CallerRun is the async-callback lookup: a caller_run_id → its thread_id +
// agent_id, so the Worker can inject the a2a_result into the caller's thread.
type CallerRun struct {
	ThreadID string
	AgentID  string
}

// A2ARunStore is the a2a run persistence surface (tasks/send/get + async
// callback lookup). Implemented by internal/store/pg.RunStore.
type A2ARunStore interface {
	CreateA2ARun(ctx context.Context, in A2ATaskInput) (A2ATask, error)
	GetA2ATask(ctx context.Context, runID, callerAgentID string) (A2ATask, error)
	FindCallerRun(ctx context.Context, callerRunID string) (CallerRun, bool, error)
	FindA2ASession(ctx context.Context, sessionID, callerAgentID string) (threadID string, found bool, err error)
}

// --- error codes (tasks 12.1) ---

// errf is a shorthand for building an *httperr.Error with a trace-friendly code.
func errf(code string, status int, msg string) *httperr.Error {
	return httperr.New(status, code, msg)
}

// Agent not visible to the caller (private + cross-team).
var ErrAgentNotVisible = errf("agent_not_visible", 403, "agent is not visible to the caller")

// Target agent is not published (draft/disabled/archived).
var ErrA2ATargetDisabled = errf("a2a_target_disabled", 403, "target agent is not published")

// Target agent or task not found (404, no enumeration leak).
var ErrA2ATargetNotFound = errf("a2a_target_not_found", 404, "a2a target not found")

// Referenced A2A session does not belong to the caller.
var ErrA2ASessionNotFound = errf("a2a_session_not_found", 404, "a2a session not found")

// Synchronous a2a_call exceeded its timeout.
var ErrA2ATimeout = errf("a2a_timeout", 504, "a2a call timed out")

// Service token httperr sentinels. The underlying parse error is the
// ErrServiceTokenExpired sentinel (service_token.go); these are the HTTP-facing
// *httperr.Error variants the Gateway responds with. ServiceTokenHTTPError maps
// a parse error to the right 401 code (expired vs invalid).
var (
	// ErrServiceTokenInvalid is the 401 httperr for a service token that failed
	// signature/type/iss/aud validation (not expiry).
	ErrServiceTokenInvalid     = errf("service_token_invalid", 401, "service token is invalid")
	httpErrServiceTokenExpired = errf("service_token_expired", 401, "service token has expired")
)

// ServiceTokenHTTPError maps a ServiceTokenSigner.Verify error to its 401
// *httperr.Error (expired vs invalid). A nil error returns nil.
func ServiceTokenHTTPError(err error) *httperr.Error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrServiceTokenExpired) {
		return httpErrServiceTokenExpired
	}
	return ErrServiceTokenInvalid
}

// WithDetail attaches a detail key/value to an *httperr.Error (nil-safe).
func WithDetail(e *httperr.Error, k string, v any) *httperr.Error {
	if e == nil {
		return nil
	}
	return e.WithDetail(k, v)
}

// A2ATimeoutError is the in-process error the a2a_call tool returns to the LLM
// when a synchronous call exceeds its timeout (the tool already issued a cancel
// before returning this). It is NOT an httperr.Error (it never crosses HTTP —
// the Worker's eino tool adapter wraps it into a tool_result).
type A2ATimeoutError struct {
	TaskID string
}

func (e *A2ATimeoutError) Error() string {
	return fmt.Sprintf("a2a call timed out (task_id=%s)", e.TaskID)
}
