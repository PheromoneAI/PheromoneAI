-- cronjobs queries (add-cronjobs-and-cleanup).
-- The 7 scheduled maintenance tasks' persistence surface. Each task scans for
-- candidates with a WHERE predicate (idempotent: re-running matches 0 rows
-- once the work is done) and processes in batches of cronjobs.batch_size. Locks
-- are taken at the task level (PG advisory lock in internal/cronjobs/leader.go),
-- not row locks, so these queries stay simple. INTERVALs are parameterized via
-- make_interval so the threshold is configurable without string interpolation.
-- Columns mirror migrations 0002 (teams), 0004 (agents/agent_memories/
-- agent_quotas), 0005 (runs/run_events), 0006 (eval_share_links), 0010
-- (checkpoints). Note: runs.agent reference column is `assistant_id` (no FK by
-- design — Agent purge must not cascade-erase run history, so agent_purge
-- deletes runs/run_events explicitly before agents).

-- name: ResetStaleRunningRuns :many
-- worker_heartbeat_timeout: flip running runs whose heartbeat is older than the
-- threshold back to pending (worker_id/heartbeat cleared so a new worker can
-- claim them). interrupted/terminal rows are NOT matched (status='running'
-- guard) — the heartbeat fallback channel owns those. Returns the reset run_ids
-- for metric counting.
UPDATE runs
SET status = 'pending',
    worker_id = NULL,
    last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - make_interval(secs => sqlc.arg('seconds'))
RETURNING run_id;

-- name: SelectPurgeableAgents :many
-- agent_purge step 1: pick up to batch_size agents soft-deleted more than N days
-- ago. deleted_at is set by the admin delete endpoint; the 30-day window gives
-- operators a restore window before physical deletion.
SELECT agent_id
FROM agents
WHERE deleted_at < NOW() - make_interval(days => sqlc.arg('days'))
ORDER BY deleted_at
LIMIT sqlc.arg('batch_size');

-- name: DeleteRunEventsByAssistant :exec
-- agent_purge step 2a: delete run_events for the agent's runs (run_events has no
-- FK to agents and no FK to runs that cascades, so we delete by thread run
-- membership first, before the runs rows go away).
DELETE FROM run_events
WHERE run_id IN (SELECT run_id FROM runs WHERE assistant_id = sqlc.arg('assistant_id'));

-- name: DeleteRunsByAssistant :execrows
-- agent_purge step 2b: delete the agent's runs. No FK to agents (audit retention
-- is the cronjob's job, not PG's), so this is explicit. :execrows returns the
-- count for the audit log.
DELETE FROM runs WHERE assistant_id = sqlc.arg('assistant_id');

-- name: DeleteMemoriesByAssistant :execrows
-- agent_purge step 2c: agent_memories has no FK to agents, so explicit. :execrows
-- returns the count for the audit log.
DELETE FROM agent_memories WHERE agent_id = sqlc.arg('assistant_id');

-- name: DeleteAgent :exec
-- agent_purge step 2d: the agent row itself. The remaining child tables
-- (agent_api_tokens/agent_skills/agent_mcp_servers/agent_members/agent_quotas)
-- are CASCADE on agents (migration 0004), so deleting the agent row clears them.
DELETE FROM agents WHERE agent_id = sqlc.arg('agent_id');

-- name: PurgeSoftDeletedTeams :many
-- team_purge: physically delete teams soft-deleted more than N days ago, BUT
-- only when no agents still reference the team (agent_purge runs first at 04:00
-- to clear 30-day-soft-deleted agents; team_purge at 04:15 then clears teams
-- whose agents are gone). NOT EXISTS guards a team that still has live or
-- not-yet-purged agents — it is skipped this run and retried next day.
DELETE FROM teams
WHERE deleted_at < NOW() - make_interval(days => sqlc.arg('days'))
  AND NOT EXISTS (
      SELECT 1 FROM agents WHERE agents.team_id = teams.team_id
  )
RETURNING team_id;

-- name: PruneFactsByAge :many
-- memory_retention step (b): delete low-confidence facts not accessed (or
-- created, when never accessed) within the age window. confidence floor and age
-- days are both configurable.
DELETE FROM agent_memories
WHERE memory_type = 'fact'
  AND confidence < sqlc.arg('min_confidence')
  AND (
      (last_accessed_at IS NOT NULL AND last_accessed_at < NOW() - make_interval(days => sqlc.arg('age_days')))
      OR
      (last_accessed_at IS NULL AND created_at < NOW() - make_interval(days => sqlc.arg('age_days')))
  )
RETURNING id;

-- name: PruneExpiredMemories :many
-- memory_retention step (c): delete memories whose explicit expires_at has
-- passed. Applies to all memory types (context rows may carry expires_at too).
DELETE FROM agent_memories
WHERE expires_at IS NOT NULL AND expires_at < NOW()
RETURNING id;

-- name: PurgeExpiredShareLinks :many
-- eval_share_cleanup: physically delete eval share links whose expires_at is
-- more than N days in the past. The post-expiry grace window keeps recently-
-- expired links around for audit before physical delete. Column is share_token
-- (PK), NOT token (spec delta typo).
DELETE FROM eval_share_links
WHERE expires_at < NOW() - make_interval(days => sqlc.arg('days'))
RETURNING share_token;

-- name: SelectStaleA2ASessions :many
-- a2a_session_gc step 1: find distinct thread_ids of a2a runs (source='a2a' —
-- CreateA2ARun hardcodes this; metadata_json->>'a2a_task' is a spec typo, that
-- key is never written) whose session is older than N days. a2a_session_id ==
-- thread_id and carries the 'a2a-session-' prefix. ix_runs_a2a_session partial
-- index accelerates the a2a_session_id filter.
SELECT DISTINCT thread_id
FROM runs
WHERE source = 'a2a'
  AND a2a_session_id IS NOT NULL
  AND thread_id LIKE 'a2a-session-%'
  AND updated_at < NOW() - make_interval(days => sqlc.arg('days'))
LIMIT sqlc.arg('batch_size');

-- name: DeleteCheckpoint :exec
-- a2a_session_gc step 2: clear the eino checkpoint blob for a stale a2a session.
-- checkpoints.id is VARCHAR(128); thread_id is VARCHAR(64) and is what the
-- runner passes as the checkpoint id. runs rows are NOT deleted (audit).
DELETE FROM checkpoints WHERE id = sqlc.arg('thread_id');

-- name: SelectFactPairsForDedup :many
-- memory_vector_dedup: load one (uid, agent_id) group's facts with embeddings
-- for in-Go pairwise cosine comparison. embedding is non-null here so <=> is
-- always defined; the Go layer skips groups with < 2 facts.
SELECT id, embedding, confidence
FROM agent_memories
WHERE uid = sqlc.arg('uid')
  AND agent_id = sqlc.arg('agent_id')
  AND memory_type = 'fact'
  AND embedding IS NOT NULL
ORDER BY id;

-- name: SelectDistinctFactUserAgent :many
-- memory_vector_dedup: enumerate the (uid, agent_id) groups that have at least
-- one fact, so the Go layer can loop and call SelectFactPairsForDedup per group.
SELECT DISTINCT uid, agent_id
FROM agent_memories
WHERE memory_type = 'fact'
  AND embedding IS NOT NULL;

-- name: DeleteMemory :exec
-- memory_vector_dedup: delete one lower-confidence duplicate fact by id.
DELETE FROM agent_memories WHERE id = sqlc.arg('id');

-- name: DeleteMemoriesByIDs :exec
-- memory_retention step (a) cleanup: batch-delete the over-cap fact ids returned
-- by SelectFactsOverCap. Uses ANY(int8[]) so a single statement clears the whole
-- batch (agent_memories.id is BIGSERIAL → int64).
DELETE FROM agent_memories WHERE id = ANY(sqlc.arg('ids')::int8[]);
