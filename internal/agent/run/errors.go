package run

import (
	"net/http"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Error codes for the external run API (add-agent-external-api). The unified
// {error, message, trace_id} body is produced by httperr.Respond. Agent-status
// failures (agent_disabled / agent_not_found) are emitted by the credentials
// Authenticator middleware before the handler runs, so they are not raised here
// directly; agent_not_found is declared for completeness but the middleware
// collapses soft-deleted + non-published into agent_disabled (403).
var (
	// ErrEmptyInput is 400 when body.input is missing or an empty array.
	ErrEmptyInput = httperr.New(http.StatusBadRequest, "empty_input", "input must be a non-empty array of messages")
	// ErrInvalidThreadID is 400 when body.thread_id exceeds 128 chars or is
	// otherwise malformed.
	ErrInvalidThreadID = httperr.New(http.StatusBadRequest, "invalid_thread_id", "thread_id must be 1-128 characters")
	// ErrRunNotFound is 404 when a run_id does not exist or belongs to another
	// agent (the scoped query returns no rows either way — no enumeration leak).
	ErrRunNotFound = httperr.New(http.StatusNotFound, "run_not_found", "run not found")
	// ErrRunTimeout is 504 when the wait endpoint polls past its deadline
	// without the run reaching a terminal state.
	ErrRunTimeout = httperr.New(http.StatusGatewayTimeout, "run_timeout", "run did not complete within the timeout")
	// ErrAgentDisabled mirrors the credentials middleware's 403 for handler-side
	// use; the middleware emits it before the handler, so this is reserved.
	ErrAgentDisabled = httperr.New(http.StatusForbidden, "agent_disabled", "agent is not available")

	// Cancel error codes (add-run-cancel-mechanism).
	// ErrInvalidCancelAction is 400 when body.action is not interrupt/rollback.
	ErrInvalidCancelAction = httperr.New(http.StatusBadRequest, "invalid_cancel_action", "action must be 'interrupt' or 'rollback'")
	// ErrRunAlreadyTerminated is 409 when a cancel targets a run that is already
	// in a terminal status (success/failed/cancelled/timeout). A run in the
	// intermediate 'interrupted' status is NOT terminated — a re-cancel is
	// idempotent (202).
	ErrRunAlreadyTerminated = httperr.New(http.StatusConflict, "run_already_terminated", "run is already in a terminal status")

	// Async-MCP-callback error codes (add-async-mcp-callback).
	// ErrRefTokenInvalid is 401 when the ref_token signature, algorithm, issuer,
	// audience, or type is wrong (anything but expiry).
	ErrRefTokenInvalid = httperr.New(http.StatusUnauthorized, "ref_token_invalid", "ref_token signature or claims are invalid")
	// ErrRefTokenExpired is 401 when the ref_token has passed its exp.
	ErrRefTokenExpired = httperr.New(http.StatusUnauthorized, "ref_token_expired", "ref_token has expired")
	// ErrRefTokenMismatch is 400 when the ref_token's thread_id/run_id do not
	// match the URL path (the token was minted for a different callback target).
	ErrRefTokenMismatch = httperr.New(http.StatusBadRequest, "ref_token_mismatch", "ref_token does not match the URL thread_id/run_id")
	// ErrCallbackAlreadyInflight is 409 when a callback for the same
	// (thread_id, tool_call_id) is already pending/running, or a concurrent
	// insert raced (unique-index 23505). The MCP server should not retry yet.
	ErrCallbackAlreadyInflight = httperr.New(http.StatusConflict, "callback_already_inflight", "a callback for this tool_call is already being processed")
	// ErrCallbackTargetThreadNotFound is 404 when the run referenced by the
	// callback (and thus its thread) does not exist. The code name follows the
	// spec; the lookup is by the original run_id from the URL.
	ErrCallbackTargetThreadNotFound = httperr.New(http.StatusNotFound, "callback_target_thread_not_found", "the run referenced by the callback was not found")
	// ErrCallbackWaitTimeout is 504 when wait=true polls past 60s without the
	// inject run reaching a terminal state. The inject run is NOT cancelled —
	// the Worker keeps processing it.
	ErrCallbackWaitTimeout = httperr.New(http.StatusGatewayTimeout, "callback_wait_timeout", "inject run did not complete within the wait timeout")
)

// Status constants mirror the runs.status CHECK constraint (migration 0005):
// pending/running/success/failed/cancelled/timeout/interrupted. The spec delta
// uses completed/canceled descriptively; the CHECK-constrained spellings are
// authoritative. Terminal states are those the wait endpoint stops polling on.
const (
	StatusPending     = "pending"
	StatusRunning     = "running"
	StatusSuccess     = "success"
	StatusFailed      = "failed"
	StatusCancelled   = "cancelled"
	StatusTimeout     = "timeout"
	StatusInterrupted = "interrupted"
)

// IsTerminal reports whether a status is a wait-stopping terminal state.
func IsTerminal(status string) bool {
	switch status {
	case StatusSuccess, StatusFailed, StatusCancelled:
		return true
	default:
		return false
	}
}

// IsTerminalForCancel reports whether a status is terminal for the cancel path:
// a cancel targeting one of these is rejected with 409 run_already_terminated.
// Unlike IsTerminal (the wait poll), this includes 'timeout' — a timed-out run
// cannot be cancelled. 'interrupted' is NOT terminal (a re-cancel is idempotent).
func IsTerminalForCancel(status string) bool {
	switch status {
	case StatusSuccess, StatusFailed, StatusCancelled, StatusTimeout:
		return true
	default:
		return false
	}
}

// Cancel action values (runs.metadata_json.abort_action). The default is
// interrupt (stop the run, keep the checkpoint); rollback stops the run AND
// marks it failed (eino's rollback API is not yet available, so rollback is a
// placeholder that writes failed + a reason — see add-run-cancel-mechanism).
const (
	ActionInterrupt = "interrupt"
	ActionRollback  = "rollback"
)

// IsValidCancelAction reports whether action is a recognized cancel action.
// An empty action is valid (defaults to interrupt at the call site).
func IsValidCancelAction(action string) bool {
	switch action {
	case ActionInterrupt, ActionRollback, "":
		return true
	default:
		return false
	}
}

// SourceAPI is the runs.source value for the external API. The CHECK
// constraint allows web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka; the
// spec's "external_api" maps to "api".
const SourceAPI = "api"

// SourceSandbox is the runs.source value for Web-sandbox runs (admin JWT
// domain). The Worker reads metadata.sandbox=true to bypass the published-state
// check so draft/disabled agents can be tested in the sandbox.
const SourceSandbox = "sandbox"

// SandboxThreadPrefix is the mandatory thread_id prefix for sandbox runs,
// isolating them from production threads (memory / billing).
const SandboxThreadPrefix = "sandbox-"
