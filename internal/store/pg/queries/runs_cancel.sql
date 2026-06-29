-- runs_cancel queries (add-run-cancel-mechanism).
-- The cancel state machine surface. MarkRunInterrupted moves a pending/running
-- run to the intermediate 'interrupted' status (the user requested cancel; the
-- Worker has not yet acknowledged) and stamps abort_action into metadata_json so
-- the Worker's epilogue knows interrupt vs rollback. The WHERE status IN
-- (pending, running) guard means a row already in 'interrupted' (idempotent
-- re-cancel) or a terminal status (success/failed/cancelled/timeout) affects 0
-- rows; the caller then reads the bare status to distinguish the two (202
-- idempotent vs 409 run_already_terminated). MarkRunFinalState is the Worker's
-- half: only an 'interrupted' run can move to cancelled/failed, so a row that
-- raced to another terminal status is NOT clobbered. ListInterruptedRunsByWorker
-- backs the heartbeat fallback channel. Columns mirror migration 0005 (gen.Run):
-- assistant_id is the agent reference, metadata_json is JSONB.

-- name: MarkRunInterrupted :one
-- Flip a pending/running run to 'interrupted' and record the requested action in
-- metadata_json (merged via || so existing metadata keys are preserved). Returns
-- the full row on a hit; 0 rows means the run was already interrupted or
-- terminal (caller disambiguates with GetRunStatusByID). abort_action is read by
-- the Worker epilogue to pick cancelled (interrupt) vs failed (rollback).
UPDATE runs SET
    status = 'interrupted',
    metadata_json = metadata_json || jsonb_build_object('abort_action', sqlc.arg('abort_action')::text),
    updated_at = NOW()
WHERE run_id = sqlc.arg('run_id') AND status IN ('pending', 'running')
RETURNING *;

-- name: GetRunStatusByID :one
-- Read the bare status of a run by run_id alone (unscoped by agent). Used by the
-- cancel path after a 0-row MarkRunInterrupted to tell 'interrupted' (idempotent
-- 202) from a terminal status (409). The cancel path has already verified agent
-- ownership, so no scope is needed here. No rows → run_not_found.
SELECT status FROM runs WHERE run_id = $1;

-- name: ListInterruptedRunsByWorker :many
-- The heartbeat fallback channel: every run this worker owns that is currently
-- 'interrupted' (cancel requested, Worker not yet acknowledged). The heartbeat
-- goroutine polls this each tick and cancels each run's local ctx via the
-- CancelRegistry, so a cancel whose Stream entry was missed still lands within
-- one heartbeat interval (5s).
SELECT run_id FROM runs WHERE worker_id = $1 AND status = 'interrupted';

-- name: MarkRunFinalState :execrows
-- The Worker's terminal write after handling a cancel. Only an 'interrupted' run
-- may transition (interrupt → cancelled, rollback → failed); a row that raced to
-- another terminal status (e.g. the reaper wrote timeout) is a 0-row no-op, not
-- an error. error_message carries the rollback reason (NULL for interrupt).
UPDATE runs SET
    status = $2,
    error_message = $3,
    completed_at = NOW(),
    updated_at = NOW()
WHERE run_id = $1 AND status = 'interrupted';

-- name: GetRunForCancelCheck :one
-- External cancel endpoint ownership check: confirm the run belongs to the
-- Authenticator-resolved agent before cancelling, so a token for agent A cannot
-- cancel agent B's run by guessing run_id. Returns 1 on a match; no rows →
-- run_not_found (404, no enumeration leak — same outcome as a missing run).
SELECT 1 FROM runs WHERE run_id = $1 AND assistant_id = $2;
