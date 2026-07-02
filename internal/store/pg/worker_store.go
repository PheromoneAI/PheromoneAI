package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
	"github.com/PheromoneAI/pheromoneai/internal/worker"
)

// Compile-time check: WorkerStoreImpl satisfies worker.WorkerStore.
var _ worker.WorkerStore = (*WorkerStore)(nil)

// WorkerStore implements worker.WorkerStore against the runs + run_events
// tables. The pool is held for the CopyFrom batch insert; the lock/update
// queries are single-statement via the sqlc Queries.
type WorkerStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewWorkerStore builds a WorkerStore over the given pool.
func NewWorkerStore(pool *pgxpool.Pool) *WorkerStore {
	return &WorkerStore{pool: pool, q: gen.New(pool)}
}

// FetchAndLock claims the next pending, thread-eligible run. The sqlc query
// takes worker_id as *string (the column is nullable); pgx.ErrNoRows maps to
// worker.ErrNoTask so the pool can sleep-and-retry on idle.
func (s *WorkerStore) FetchAndLock(ctx context.Context, workerID string) (worker.Run, error) {
	wid := workerID
	row, err := s.q.FetchAndLock(ctx, &wid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return worker.Run{}, worker.ErrNoTask
		}
		return worker.Run{}, err
	}
	return runToTask(row), nil
}

// UpdateRunStatus moves a running run to a terminal state. The status='running'
// guard means a row already moved by cancel/timeout is a 0-row no-op; the
// caller treats 0 rows as "already terminal", not an error.
func (s *WorkerStore) UpdateRunStatus(ctx context.Context, p worker.UpdateRunStatusParams) (int64, error) {
	return s.q.UpdateRunStatus(ctx, gen.UpdateRunStatusParams{
		RunID:        p.RunID,
		Status:       string(p.Status),
		Output:       p.Output,
		ErrorMessage: p.ErrorMessage,
		InputTokens:  p.InputTokens,
		OutputTokens: p.OutputTokens,
		TotalTokens:  p.TotalTokens,
		DurationMs:   p.DurationMs,
	})
}

// BatchHeartbeat refreshes last_heartbeat_time for every running run this
// worker owns. The sqlc query takes worker_id as *string.
func (s *WorkerStore) BatchHeartbeat(ctx context.Context, workerID string) error {
	wid := workerID
	_, err := s.q.BatchHeartbeat(ctx, &wid)
	return err
}

// CancelRunningRun flips a still-running run to cancelled. Idempotent: 0 rows
// if the row was already terminal (cancel/timeout race).
func (s *WorkerStore) CancelRunningRun(ctx context.Context, runID string) error {
	_, err := s.q.CancelRunningRun(ctx, runID)
	return err
}

// ListInterruptedRunsByWorker returns the run_ids this worker owns that are
// currently 'interrupted' (cancel requested, not yet acknowledged). The
// heartbeat goroutine polls this each tick as the cancel fallback channel: any
// run here has its local ctx cancelled via the CancelRegistry. The sqlc query
// takes worker_id as *string (nullable column).
func (s *WorkerStore) ListInterruptedRunsByWorker(ctx context.Context, workerID string) ([]string, error) {
	wid := workerID
	return s.q.ListInterruptedRunsByWorker(ctx, &wid)
}

// MarkRunFinalState moves an 'interrupted' run to its cancel terminal state
// (cancelled for interrupt, failed for rollback). The status='interrupted' guard
// means a row that raced to another terminal status is a 0-row no-op. Returns
// rows affected.
func (s *WorkerStore) MarkRunFinalState(ctx context.Context, runID, status string, errorMessage *string) (int64, error) {
	return s.q.MarkRunFinalState(ctx, gen.MarkRunFinalStateParams{
		RunID:        runID,
		Status:       status,
		ErrorMessage: errorMessage,
	})
}

// BatchInsertRunEvents flushes a run's event stream to run_events via pgx
// CopyFrom (one binary COPY, fastest path for bulk insert). Each row carries
// run_id/thread_id/event_type/payload; seq is a separate column for the
// (run_id, seq) replay index. created_at stamps NOW.
func (s *WorkerStore) BatchInsertRunEvents(ctx context.Context, runID, threadID string, events []worker.RunEventRecord) error {
	if len(events) == 0 {
		return nil
	}
	now := time.Now()
	rows := make([][]any, len(events))
	for i, e := range events {
		rows[i] = []any{runID, threadID, e.EventType, e.Payload, e.Seq, now}
	}
	_, err := s.pool.CopyFrom(
		ctx,
		pgx.Identifier{"run_events"},
		[]string{"run_id", "thread_id", "event_type", "payload", "seq", "created_at"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			return rows[i], nil
		}),
	)
	return err
}

// runToTask maps a gen.Run row to the worker.Run the runner consumes. Only the
// columns the runner needs are projected; the rest (token counts, timestamps)
// are written back by UpdateRunStatus, not read here.
func runToTask(r gen.Run) worker.Run {
	return worker.Run{
		RunID:         r.RunID,
		ThreadID:      r.ThreadID,
		AgentID:       r.AssistantID,
		Source:        r.Source,
		Input:         r.Input,
		MetadataJSON:  r.MetadataJson,
		Priority:      r.Priority,
		CreatedAt:     r.CreatedAt.Time,
		CallerAgentID: r.CallerAgentID,
		CallerRunID:   r.CallerRunID,
		A2ASessionID:  r.A2aSessionID,
		A2AWaitMode:   r.A2aWaitMode,
	}
}
