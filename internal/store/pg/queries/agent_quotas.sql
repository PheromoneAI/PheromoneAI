-- agent_quotas CRUD queries (add-rate-limit-quota, Phase 8).
-- One row per Agent (PK = agent_id, CASCADE on Agent delete). Nullable limit
-- columns mean "unlimited on that dimension"; the middleware treats 0/NULL as
-- unlimited. total_tokens_window is NOT NULL DEFAULT 'month' (CHECK day/week/month).

-- name: GetAgentQuota :one
-- Return the quota row for an agent, or no rows (caller returns DefaultQuotaConfig).
SELECT * FROM agent_quotas
WHERE agent_id = $1;

-- name: UpsertAgentQuota :exec
-- INSERT ... ON CONFLICT (agent_id) DO UPDATE. Nullable limits are written as
-- NULL when the caller passes 0 (unlimited), matching the schema semantics.
INSERT INTO agent_quotas (
    agent_id,
    total_tokens_limit,
    total_tokens_window,
    per_user_daily_limit,
    per_user_hourly_limit,
    rpm_limit,
    soft_limit,
    enabled,
    updated_by,
    created_at,
    updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, NOW(), NOW()
)
ON CONFLICT (agent_id) DO UPDATE SET
    total_tokens_limit     = EXCLUDED.total_tokens_limit,
    total_tokens_window    = EXCLUDED.total_tokens_window,
    per_user_daily_limit   = EXCLUDED.per_user_daily_limit,
    per_user_hourly_limit  = EXCLUDED.per_user_hourly_limit,
    rpm_limit              = EXCLUDED.rpm_limit,
    soft_limit             = EXCLUDED.soft_limit,
    enabled                = EXCLUDED.enabled,
    updated_by             = EXCLUDED.updated_by,
    updated_at             = NOW();

-- name: DeleteAgentQuota :exec
DELETE FROM agent_quotas
WHERE agent_id = $1;

-- name: QuotaHistory :many
-- Per-day usage aggregation from runs for the history curve (design §"历史曲线
-- SQL"). Excludes sandbox/eval runs (IS DISTINCT FROM handles NULL). grouped by
-- calendar day (UTC). days is the lookback window (caller binds $1 = agent_id,
-- $2 = days::int).
SELECT
    date_trunc('day', created_at)::timestamptz AS day,
    COUNT(*)::bigint              AS requests,
    COALESCE(SUM(total_tokens), 0)::bigint AS tokens
FROM runs
WHERE assistant_id = $1
  AND created_at >= NOW() - make_interval(days => $2::int)
  AND metadata_json->>'sandbox' IS DISTINCT FROM 'true'
  AND metadata_json->>'eval' IS DISTINCT FROM 'true'
GROUP BY day
ORDER BY day ASC;
