package a2a

import (
	"context"
	"fmt"
	"time"
)

// DefaultCallTimeout is the a2a_call synchronous wait ceiling (spec: 300s).
const DefaultCallTimeout = 300 * time.Second

// ErrWaitTimeout is returned by A2AGateway.WaitStatus when the synchronous wait
// exceeded its timeout. The a2a_call tool turns it into an *A2ATimeoutError
// after issuing a cancel.
var ErrWaitTimeout = fmt.Errorf("a2a wait timeout")

// SendTaskRequest is the a2a_call tool's resolved request to the Gateway's
// /a2a/tasks/send. ServiceToken is read from the context (the Worker mints it
// per run); CallerAgentID / CallerRunID come from the context too. WaitMode
// true = synchronous (the tool waits for the result); false = async (immediate
// return, the Worker injects the result as an external_event later).
type SendTaskRequest struct {
	TargetAgentID string
	Message       string
	SessionID     string // empty → Gateway generates one
	WaitMode      bool
	WebhookURL    string // external async callback (empty for internal a2a_call)
	ServiceToken  string // X-Service-Token header
	CallerAgentID string
	CallerRunID   string
}

// SendTaskResponse is the /a2a/tasks/send 200 body: the new task_id (= run_id),
// its initial status, and the session_id (generated or reused).
type SendTaskResponse struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	SessionID string `json:"session_id"`
}

// A2AGateway is the Gateway-call surface the a2a_call tool depends on. The
// Worker wires the real HTTP + Redis implementation; tests inject a fake. It is
// defined in the a2a package (consumer-side) so the tool does not depend on
// net/http or go-redis directly.
type A2AGateway interface {
	// SendTask POSTs /a2a/tasks/send with the X-Service-Token. Returns the
	// task_id + session_id.
	SendTask(ctx context.Context, req SendTaskRequest) (SendTaskResponse, error)
	// GetTask POSTs /a2a/tasks/get to read a task's final status + output/error.
	GetTask(ctx context.Context, taskID string) (A2ATask, error)
	// CancelTask POSTs /a2a/tasks/cancel (best-effort; the tool cancels on timeout).
	CancelTask(ctx context.Context, taskID string) error
	// WaitStatus blocks until the target run reaches a terminal status, or the
	// timeout elapses (→ ErrWaitTimeout). It first polls the run status (to
	// catch a run that already finished before the SUBSCRIBE), then SUBSCRIBEs
	// to run:{task_id}:status. The implementation lives in the Worker (direct
	// go-redis) per the sync-wait decision.
	WaitStatus(ctx context.Context, taskID string, timeout time.Duration) (string, error)
}

// isTerminalStatus reports whether a run status ends the a2a_call wait. Mirrors
// run.IsTerminal (success/failed/cancelled) + timeout.
func isTerminalStatus(status string) bool {
	switch status {
	case "success", "failed", "cancelled", "timeout":
		return true
	}
	return false
}
