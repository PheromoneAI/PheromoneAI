-- runs_worker queries (add-worker-with-eino).
-- The worker task-queue surface. FetchAndLock atomically claims a pending run
-- for a worker while enforcing thread-level mutual exclusion (no two runs of
-- the same thread run concurrently). UpdateRunStatus writes the terminal state
-- guarded by status='running' so a cancel/timeout that already moved the row is
-- NOT clobbered. BatchHeartbeat touches every running row a worker owns in one
-- statement. Columns mirror migration 0005 (see gen.Run): assistant_id is the
-- agent reference, worker_id/last_heartbeat_time/started_at are stamped by the
-- worker, status is CHECK-constrained to pending/running/success/failed/
-- cancelled/timeout/interrupted.

-- name: FetchAndLock :one
-- Claim the next pending run for this worker. The CTE picks one pending row
-- whose thread has NO currently-running run (thread-level mutual exclusion),
-- ordered by priority DESC then FIFO, under FOR UPDATE SKIP LOCKED so multiple
-- workers polling concurrently each grab a different row without blocking. The
-- outer UPDATE flips it to running and stamps worker_id/heartbeat/started_at.
-- No pending+eligible row → pgx.ErrNoRows, which the store maps to ErrNoTask.
WITH next_task AS (
    SELECT runs.run_id
    FROM runs
    WHERE runs.status = 'pending'
      AND NOT EXISTS (
          SELECT 1 FROM runs AS r2
          WHERE r2.thread_id = runs.thread_id
            AND r2.status = 'running'
      )
    ORDER BY runs.priority DESC, runs.created_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE runs SET
    status = 'running',
    worker_id = $1,
    last_heartbeat_time = NOW(),
    started_at = NOW()
FROM next_task
WHERE runs.run_id = next_task.run_id
RETURNING runs.*;

-- name: UpdateRunStatus :execrows
-- Move a running run to a terminal state. The status='running' guard prevents
-- overwriting a row that a cancel signal or heartbeat-reaper cronjob already
-- moved to cancelled/timeout: such an UPDATE affects 0 rows (not an error — the
-- caller treats 0 rows as "already terminal, nothing to do"). output is the
-- JSONB result (NULL on failure); error_message is the failure reason (NULL on
-- success); completed_at stamps the end; token counts + duration_ms are the run
-- accounting. The caller passes output/error_message as []byte / *string.
UPDATE runs SET
    status = $2,
    output = $3,
    error_message = $4,
    completed_at = NOW(),
    input_tokens = $5,
    output_tokens = $6,
    total_tokens = $7,
    duration_ms = $8,
    updated_at = NOW()
WHERE run_id = $1 AND status = 'running';

-- name: BatchHeartbeat :execrows
-- One statement refreshes last_heartbeat_time for every running row this worker
-- owns. Called every heartbeat_interval_seconds (default 5s) by the heartbeat
-- goroutine. A DB blip here is WARN-logged and retried next tick; it never
-- stops the worker pool.
UPDATE runs SET
    last_heartbeat_time = NOW(),
    updated_at = NOW()
WHERE worker_id = $1 AND status = 'running';

-- name: GetRunForWorker :one
-- Fetch the full run row by run_id (unscoped by agent — the worker already
-- resolved the run via FetchAndLock, so the agent scoping the external API
-- enforces does not apply). Used by the runner to read input/metadata_json
-- after FetchAndLock returns only the row the pool handed it. No rows →
-- run_not_found (the store maps pgx.ErrNoRows).
SELECT * FROM runs WHERE run_id = $1;

-- name: CancelRunningRun :execrows
-- Best-effort cancel fallback: flip a still-running run to cancelled. Called by
-- the cancel path AFTER the eino runner has exited on ctx.Done(). The
-- status='running' guard means if the Gateway already wrote cancelled (or the
-- reaper wrote timeout), this is a 0-row no-op. Idempotent.
UPDATE runs SET
    status = 'cancelled',
    completed_at = NOW(),
    updated_at = NOW()
WHERE run_id = $1 AND status = 'running';
