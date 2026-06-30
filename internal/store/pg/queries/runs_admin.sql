-- runs admin queries (add-web-agent-detail-tabs).
-- Read-only run history for the Web LogsTab. Scoped by assistant_id (agent_id)
-- so a caller cannot enumerate another agent's runs. List supports status/source
-- filters + created_at DESC pagination; detail returns input/output/metadata for
-- the RunDetailDrawer; events returns the run_events stream ordered by seq.

-- name: ListRunsByAgent :many
-- Page of runs for an agent, newest first. status/source are optional filters
-- (empty string = no filter). caller_agent_id is surfaced for the A2A caller
-- column; operator is metadata_json->>'operator_user_id'. total via CountRunsByAgent.
SELECT
    run_id, thread_id, assistant_id, source, status,
    caller_agent_id,
    metadata_json->>'operator_user_id' AS operator_user_id,
    duration_ms, input_tokens, output_tokens, total_tokens,
    error_message, created_at, completed_at
FROM runs
WHERE assistant_id = $1
  AND ($2::text = '' OR status = $2)
  AND ($3::text = '' OR source = $3)
ORDER BY created_at DESC
LIMIT $4 OFFSET $5;

-- name: CountRunsByAgent :one
SELECT COUNT(*) FROM runs
WHERE assistant_id = $1
  AND ($2::text = '' OR status = $2)
  AND ($3::text = '' OR source = $3);

-- name: GetRunDetailByAgent :one
-- Full run row scoped by agent for the detail drawer (input/output/metadata).
SELECT * FROM runs
WHERE run_id = $1 AND assistant_id = $2;

-- name: ListRunEventsByRun :many
-- run_events stream for the detail drawer, ordered by per-run seq.
SELECT id, run_id, thread_id, event_type, payload, seq, created_at
FROM run_events
WHERE run_id = $1
ORDER BY seq ASC;
