-- runs_callback queries (add-async-mcp-callback).
-- The async-callback dedup + inject-run surface. FindRunByToolCallID backs the
-- gateway's two dedup checks: (1) is there an inflight run for this
-- (thread_id, tool_call_id)? → 409 callback_already_inflight; (2) is there an
-- already-succeeded run? → 200 {status:"already_processed"} (idempotent, no new
-- run). It keys on metadata_json->>'tool_call_id' (the async task's stable id,
-- NOT run_id — the original run may have ended, which is the async point).
-- InsertInjectRun writes the priority=10 pending row the Worker's queue scan
-- claims ahead of ordinary (priority=0) runs; the partial unique index
-- uq_runs_thread_tool_call (migration 0011) turns a concurrent duplicate insert
-- into 23505, which the store maps to ErrCallbackAlreadyInflight. GetInjectRunStatus
-- backs the wait=true poll. Columns mirror migration 0005 (gen.Run): assistant_id
-- is the agent reference, input/metadata_json are JSONB, metadata_json holds the
-- tool_call_id convention key.

-- name: FindRunByToolCallID :one
-- Look up a run by (thread_id, tool_call_id) within the given statuses. Used
-- twice by the callback handler: statuses=['pending','running'] → inflight
-- (409); statuses=['success'] → already_processed (200). The
-- metadata_json->>'tool_call_id' predicate is backed by ix_runs_metadata_tool_call
-- (GIN) and uq_runs_thread_tool_call (partial unique expression index). No rows
-- → not found (the caller proceeds to insert).
SELECT run_id, status FROM runs
WHERE thread_id = sqlc.arg('thread_id')
  AND metadata_json->>'tool_call_id' = sqlc.arg('tool_call_id')::text
  AND status = ANY(sqlc.arg('statuses')::text[])
LIMIT 1;

-- name: InsertInjectRun :one
-- Insert a pending inject run at elevated priority so the Worker's
-- priority-DESC queue scan claims it before ordinary (priority=0) runs. source
-- is 'api' (the CHECK constraint has no 'external_event' value; the
-- distinguishing signal lives in metadata_json.source='external_event'). status
-- is 'pending'; started_at/completed_at are NULL (the worker stamps them). A
-- concurrent insert for the same (thread_id, tool_call_id) fails with 23505 on
-- uq_runs_thread_tool_call — the store maps that to ErrCallbackAlreadyInflight.
INSERT INTO runs (
    run_id, thread_id, assistant_id, source, input, metadata_json, status, priority
) VALUES (
    sqlc.arg('run_id'),
    sqlc.arg('thread_id'),
    sqlc.arg('assistant_id'),
    'api',
    sqlc.arg('input'),
    sqlc.arg('metadata_json'),
    'pending',
    sqlc.arg('priority')
)
RETURNING *;

-- name: GetInjectRunStatus :one
-- Bare status + output/error_message read for the wait=true poll. Unscoped (the
-- callback path has already validated the ref_token binding the original run;
-- the inject run_id is the freshly-inserted one the handler owns). No rows →
-- run_not_found (a vanished inject run mid-poll is treated as not found).
SELECT status, output, error_message FROM runs WHERE run_id = sqlc.arg('run_id');
