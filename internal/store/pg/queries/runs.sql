-- runs queries (add-agent-external-api).
-- The runs table is both the execution log and the task queue: the gateway
-- writes a pending row on stream/wait entry; the worker later picks it up via
-- Advisory Lock (add-worker-with-eino). The columns mirror migration 0005: the
-- agent reference is assistant_id (no FK, by design — audit retention survives
-- an agent purge), input/output/metadata_json are JSONB ([]byte in Go), and
-- status is CHECK-constrained to pending/running/success/failed/cancelled/
-- timeout/interrupted. Note the schema uses success/cancelled (not the
-- completed/canceled spellings in the spec delta — those are descriptive typos;
-- the CHECK constraint is authoritative).

-- name: CreateRun :one
-- Insert a pending run row. run_id/thread_id/assistant_id are required; source
-- defaults to 'api' for the external API (the CHECK constraint allows
-- web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka — there is no
-- 'external_api' value, so the spec's "source: external_api" maps to 'api').
-- input + metadata_json are JSONB []byte from the caller. status is 'pending';
-- started_at/completed_at are left NULL (the worker stamps them).
INSERT INTO runs (
    run_id, thread_id, assistant_id, source, input, metadata_json, status
) VALUES (
    $1, $2, $3, $4, $5, $6, 'pending'
)
RETURNING *;

-- name: GetRunByIDAndAgent :one
-- Fetch a full run row scoped by agent (assistant_id) so a caller cannot read
-- another agent's run by guessing run_id. Used by GET /runs/:rid. No rows →
-- run_not_found (the store maps pgx.ErrNoRows).
SELECT * FROM runs
WHERE run_id = $1 AND assistant_id = $2;

-- name: GetRunStatus :one
-- Read-only status poll for the wait endpoint. No FOR UPDATE lock — wait is a
-- pure read of the row the worker is mutating. Returns the bare status string.
SELECT status FROM runs
WHERE run_id = $1 AND assistant_id = $2;

-- name: GetRunAgentID :one
-- Resolve a run_id to its agent (assistant_id) WITHOUT scope, for the join
-- endpoint's RBAC check (the run may belong to any agent the user can read).
-- No rows → run_not_found. Not used by the external API (which scopes by the
-- Authenticator-resolved agent_id).
SELECT assistant_id FROM runs
WHERE run_id = $1;
