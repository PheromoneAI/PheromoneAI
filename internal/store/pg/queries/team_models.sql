-- team_models CRUD queries (add-model-management).
-- API keys are stored AES-256-GCM encrypted (api_key_encrypted); the store
-- layer never reads/writes plaintext. agents.model_name references
-- team_models.id (FK added by 0008), so the in-use guard counts agents by
-- model_name = the model's id.

-- name: CreateTeamModel :one
-- Insert a team_models row. api_key_encrypted is already-encrypted ciphertext
-- (the handler encrypts via KeyManager before calling). created_at/updated_at
-- default to NOW().
INSERT INTO team_models (
    id, team_id, name, provider, model_name, api_base_url, api_key_encrypted,
    default_max_tokens, default_temperature, default_top_p,
    rate_limit_per_min, max_tokens_per_day, enabled, created_by,
    created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14,
    NOW(), NOW()
)
RETURNING *;

-- name: GetTeamModelByID :one
-- Return the model by id, scoped to team_id so a cross-team caller cannot read
-- another team's model via id guessing.
SELECT * FROM team_models
WHERE id = $1 AND team_id = $2;

-- name: GetTeamModelByIDUnscoped :one
-- Return the model by id with no team filter. Used by the worker loader, which
-- resolves agent → model by id (the agent row already carries the team). Admin
-- handlers MUST use the scoped GetTeamModelByID.
SELECT * FROM team_models
WHERE id = $1;

-- name: ListTeamModels :many
-- All models for a team, newest first.
SELECT * FROM team_models
WHERE team_id = $1
ORDER BY created_at DESC;

-- name: UpdateTeamModel :one
-- Full-row patch: the handler loads the current row and supplies every field,
-- substituting the new value for changed columns and the current value for
-- unchanged ones. This avoids dynamic SQL while still supporting partial
-- patches. Nullable columns (api_base_url, rate_limit_per_min,
-- max_tokens_per_day) take pointer params; NULL clears them. updated_at bumped.
UPDATE team_models
SET name                 = $3,
    api_base_url         = $4,
    api_key_encrypted    = $5,
    default_max_tokens   = $6,
    default_temperature  = $7,
    default_top_p        = $8,
    rate_limit_per_min   = $9,
    max_tokens_per_day   = $10,
    enabled              = $11,
    updated_at           = NOW()
WHERE id = $1 AND team_id = $2
RETURNING *;

-- name: DeleteTeamModel :exec
-- Physical delete (no soft-delete: model counts per team are small and the
-- human label makes add/remove obvious). Caller guards with
-- CountAgentsUsingModel first; the agents FK is ON DELETE SET NULL so any
-- race-window reference is nullified rather than blocking the delete.
DELETE FROM team_models
WHERE id = $1 AND team_id = $2;

-- name: CountAgentsUsingModel :one
-- Active agents whose model_name references this model id. Drives the 409
-- model_in_use guard. Soft-deleted agents (deleted_at IS NOT NULL) do not
-- count. The short window where a delete races a new agent reference is
-- accepted: the agents FK SET NULL nulls the pin and the agent fails loudly on
-- next run instead of silently using a gone model.
SELECT COUNT(*) FROM agents
WHERE model_name = $1 AND deleted_at IS NULL;

-- name: ListAgentsUsingModel :many
-- Up to 20 active agents referencing the model, for the 409 model_in_use body.
-- Limited server-side so a heavily-referenced model cannot balloon the error
-- response.
SELECT agent_id, name FROM agents
WHERE model_name = $1 AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT 20;
