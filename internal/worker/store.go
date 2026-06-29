// Package worker runs the eino execution engine. The Pool polls the runs table
// for pending tasks (Advisory Lock + FOR UPDATE SKIP LOCKED), hands each to a
// Runner that builds an eino agent and streams events through the streambridge
// Publisher, and persists the terminal state + run_events audit. A heartbeat
// goroutine refreshes last_heartbeat_time so the cronjob reaper can reclaim
// crashed runs.
//
// Layout:
//   - store.go        WorkerStore interface + Run task + ErrNoTask (consumer-side)
//   - id.go           worker ID generation (HOSTNAME / hostname-pid)
//   - pool.go         semaphore + goroutine pool main loop
//   - heartbeat.go    5s heartbeat goroutine
//   - cancel.go       SubscribeCancel → local ctx cancel + cancel fallback
//   - runner.go       eino agent build + event conversion + retry/fallback
//   - events.go       eino AgentEvent → streambridge StreamEvent mapping + seq
//   - probe.go        /health /ready /metrics probe server (existing)
//   - checkpoint/     PG adk.CheckPointStore
package worker

import (
	"context"
	"errors"
	"time"
)

// ErrNoTask is returned by FetchAndLock when no pending, thread-eligible run is
// available. The pool treats it as "idle, sleep and retry" — not an error.
var ErrNoTask = errors.New("worker: no pending task")

// Run is a task the pool handed to a runner. It carries the row columns the
// runner needs: identifiers, the JSONB input/metadata the gateway wrote, and
// the source (sandbox runs skip the published-status check). Nullable columns
// are projected to zero values; the runner reads metadata_json.sandbox.
type Run struct {
	RunID        string
	ThreadID     string
	AgentID      string // runs.assistant_id
	Source       string
	Input        []byte // JSONB []schema.Message-shape messages
	MetadataJSON []byte
	Priority     int32
	CreatedAt    time.Time
	// A2A caller binding (nullable runs columns; nil when not an A2A run).
	CallerAgentID *string
	CallerRunID   *string
	A2ASessionID  *string
	A2AWaitMode   *bool
}

// TerminalStatus is the run status UpdateRunStatus writes. The runner passes
// one of success/failed/cancelled/timeout. The store's WHERE status='running'
// guard means a row already moved by cancel/timeout is a 0-row no-op.
type TerminalStatus string

const (
	StatusSuccess   TerminalStatus = "success"
	StatusFailed    TerminalStatus = "failed"
	StatusCancelled TerminalStatus = "cancelled"
	StatusTimeout   TerminalStatus = "timeout"
)

// UpdateRunStatusParams is the terminal-state write. Output is the JSONB result
// (nil on failure); ErrorMessage is the failure reason (nil on success); token
// counts + duration are the run accounting. RowsAffected is 1 on a real
// transition, 0 if the row was already terminal (cancel/timeout race) — the
// caller treats 0 as "already terminal, nothing to do", not an error.
type UpdateRunStatusParams struct {
	RunID        string
	Status       TerminalStatus
	Output       []byte
	ErrorMessage *string
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	DurationMs   int64
}

// RunEventRecord is one event the runner flushes to run_events on run
// completion. Seq is the per-run monotonic counter the runner maintained; the
// (run_id, seq) pair is the replay order. Payload is the raw JSONB the
// streambridge event carried.
type RunEventRecord struct {
	Seq       int64
	EventType string
	Payload   []byte
}

// WorkerStore is the persistence surface the pool + runner need, defined here
// (consumer-side) and implemented by internal/store/pg. It is separate from
// run.Store (the external-API read surface) because the worker writes/locks
// rows the external API only reads.
type WorkerStore interface {
	// FetchAndLock atomically claims the next pending, thread-eligible run for
	// workerID and stamps it running. No task → ErrNoTask.
	FetchAndLock(ctx context.Context, workerID string) (Run, error)
	// UpdateRunStatus moves a running run to a terminal state (guarded by
	// status='running'). Returns rows affected (0 = already terminal).
	UpdateRunStatus(ctx context.Context, p UpdateRunStatusParams) (int64, error)
	// BatchHeartbeat refreshes last_heartbeat_time for every running run this
	// worker owns, in one statement.
	BatchHeartbeat(ctx context.Context, workerID string) error
	// CancelRunningRun flips a still-running run to cancelled (idempotent; 0
	// rows if already terminal). The cancel-path fallback after the eino
	// runner exits on ctx.Done().
	CancelRunningRun(ctx context.Context, runID string) error
	// ListInterruptedRunsByWorker returns every run this worker owns that is
	// currently 'interrupted' (cancel requested, not yet acknowledged). The
	// heartbeat goroutine polls this each tick as the cancel fallback channel.
	ListInterruptedRunsByWorker(ctx context.Context, workerID string) ([]string, error)
	// MarkRunFinalState moves an 'interrupted' run to its cancel terminal state
	// (cancelled for interrupt, failed for rollback). The status='interrupted'
	// guard means a row that raced to another terminal status is a 0-row no-op.
	// Returns rows affected (0 = already moved).
	MarkRunFinalState(ctx context.Context, runID, status string, errorMessage *string) (int64, error)
	// BatchInsertRunEvents flushes the run's event stream to run_events for
	// audit/replay. Single transaction.
	BatchInsertRunEvents(ctx context.Context, runID, threadID string, events []RunEventRecord) error
}
