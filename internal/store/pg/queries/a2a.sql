-- a2a queries (add-a2a-protocol).
-- The A2A subdomain's persistence surface: discover_agents (visibility-filtered
-- catalog), agent_card read/write, a2a run creation (carrying caller_agent_id /
-- caller_run_id / a2a_session_id / a2a_wait_mode), a2a task get (scoped by the
-- caller), and the caller-thread lookup the async-callback path needs. Columns
-- mirror migrations 0004 (agents.agent_card/visibility/team_id) and 0005
-- (runs.caller_agent_id/caller_run_id/a2a_session_id/a2a_wait_mode — already
-- present, no new migration).

-- name: DiscoverAgents :many
-- List published agents the caller may see, excluding the caller itself, with
-- optional skill / keyword / mode filters. Visibility rule: same team OR
-- visibility='public'. The skill filter matches agent_card->'skills' containing
-- a skill whose name = $skill (the card is rebuilt on skill changes, so it is
-- the authoritative skill list). keyword is a case-insensitive LIKE over name
-- OR description. Capped at 50 (spec). caller_team_id is a string: empty means
-- "no caller team" (a direct user JWT) → only public agents are visible; non-
-- empty → same-team OR public. caller_agent_id empty means no caller (also a
-- direct user call) → the self-exclusion is a no-op.
SELECT agent_id, name, description, agent_card
FROM agents
WHERE status = 'published'
  AND deleted_at IS NULL
  AND (sqlc.arg('caller_agent_id')::text = '' OR agent_id != sqlc.arg('caller_agent_id')::text)
  AND (sqlc.arg('caller_team_id')::text = '' OR team_id = sqlc.arg('caller_team_id')::text OR visibility = 'public')
  AND (sqlc.arg('skill')::text = '' OR agent_card->'skills' @> jsonb_build_array(jsonb_build_object('name', sqlc.arg('skill')::text)))
  AND (
       sqlc.arg('keyword')::text = ''
       OR LOWER(name) LIKE LOWER('%' || sqlc.arg('keyword')::text || '%')
       OR LOWER(description) LIKE LOWER('%' || sqlc.arg('keyword')::text || '%')
  )
ORDER BY name
LIMIT 50;

-- name: UpdateAgentCard :exec
-- Write the rebuilt Agent Card JSONB. Called by the publish / PATCH handlers
-- after MaybeRebuildAgentCard. updated_at bumped so list ordering reflects the
-- refresh. Tombstoned rows are skipped (deleted_at IS NULL).
UPDATE agents
SET agent_card = sqlc.arg('agent_card'), updated_at = NOW()
WHERE agent_id = sqlc.arg('agent_id') AND deleted_at IS NULL;

-- name: GetAgentForCard :one
-- Read the agent_card + visibility + status for the .well-known endpoint. The
-- caller (handler) applies the visibility check (public vs same-team) after
-- reading; this query is unscoped so the handler can return 404 for a soft-
-- deleted agent and 403 for a private cross-team agent. deleted_at is returned
-- so the handler distinguishes 404 (deleted) from 403 (private).
SELECT agent_id, agent_card, visibility, team_id, status, deleted_at
FROM agents
WHERE agent_id = $1;

-- name: CreateA2ARun :one
-- Insert a pending A2A run. Unlike CreateRun, this carries the A2A caller
-- binding columns: caller_agent_id (the agent that issued a2a_call, null when a
-- user calls /a2a/tasks/send directly), caller_run_id (the caller's run_id, so
-- the async callback can inject the result back into the caller's thread),
-- a2a_session_id (== thread_id, groups an A2A conversation), a2a_wait_mode
-- (true=synchronous caller waits, false=async external_event callback). source
-- is 'a2a' (CHECK-constrained). status 'pending'; worker stamps started/completed.
INSERT INTO runs (
    run_id, thread_id, assistant_id, source, input, metadata_json, status,
    caller_agent_id, caller_run_id, a2a_session_id, a2a_wait_mode
) VALUES (
    sqlc.arg('run_id'),
    sqlc.arg('thread_id'),
    sqlc.arg('assistant_id'),
    'a2a',
    sqlc.arg('input'),
    sqlc.arg('metadata_json'),
    'pending',
    sqlc.arg('caller_agent_id'),
    sqlc.arg('caller_run_id'),
    sqlc.arg('a2a_session_id'),
    sqlc.arg('a2a_wait_mode')
)
RETURNING *;

-- name: GetA2ATask :one
-- tasks/get: read a run the caller (caller_agent_id) initiated, OR that a user
-- JWT owns via the agent membership (caller_agent_id IS NULL path is not
-- reachable here — the handler resolves the user's agent scope separately).
-- Scoped by caller_agent_id so agent A cannot read agent B's a2a tasks by
-- guessing run_id. No rows → a2a_target_not_found (404, no enumeration leak).
SELECT run_id, status, output, error_message, assistant_id
FROM runs
WHERE run_id = sqlc.arg('run_id')
  AND (caller_agent_id = sqlc.arg('caller_agent_id') OR sqlc.arg('caller_agent_id')::text = '');

-- name: FindCallerRun :one
-- Async callback: resolve a caller_run_id to its thread_id + assistant_id so the
-- Worker can inject the a2a_result external_event into the caller's thread (the
-- caller's agent picks it up on eino Resume). Unscoped — the Worker is the
-- status writer and already trusts the run row it just finished. No rows → the
-- caller run vanished (skip the callback, WARN).
SELECT thread_id, assistant_id FROM runs
WHERE run_id = sqlc.arg('caller_run_id');

-- name: FindA2ASession :one
-- session reuse check: when /a2a/tasks/send carries a non-empty session_id, the
-- caller must already own a run in that session (same caller_agent_id). Returns
-- the prior thread_id (== session_id, since a2a_session_id IS thread_id) so the
-- handler reuses the conversation. No rows → treat as a new session (a2a_session_
-- not_found is NOT returned here; the handler falls back to generating a fresh
-- session per the same-caller-only rule).
SELECT thread_id FROM runs
WHERE a2a_session_id = sqlc.arg('a2a_session_id')
  AND caller_agent_id = sqlc.arg('caller_agent_id')
LIMIT 1;
