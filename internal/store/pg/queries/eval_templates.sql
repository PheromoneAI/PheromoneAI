-- eval_templates queries (add-eval-system).
-- The template library: builtin (seeded by 0007) + user/organization (created at
-- runtime). scenario_json is a complete scenario definition copied into a new
-- eval_scenarios row on /use. Soft-deleted via deleted_at. Templates have NO FK
-- to agents (they're cross-Agent); eval_scenarios.template_id references them
-- with NO FK so a deleted template doesn't cascade-delete derived scenarios.

-- name: ListEvalTemplates :many
-- List visible templates for a user: all system/builtin templates + the user's
-- own organization templates. Other users' private templates are excluded.
-- Optional category filter (empty string → all categories).
SELECT * FROM eval_templates
WHERE deleted_at IS NULL
  AND (source = 'builtin' OR created_by = sqlc.arg('created_by'))
  AND (sqlc.arg('category')::text = '' OR category = sqlc.arg('category')::text)
ORDER BY usage_count DESC, created_at DESC;

-- name: GetEvalTemplate :one
-- Fetch a live template by id. No rows → template_not_found (404).
SELECT * FROM eval_templates
WHERE template_id = $1 AND deleted_at IS NULL;

-- name: CreateEvalTemplate :one
-- Insert a user/organization template (source is 'user' or 'organization'; the
-- store passes the scenario_json verbatim). builtin templates come from the
-- 0007 seed, not this path.
INSERT INTO eval_templates (
    template_id, name, description, category, source, created_by, scenario_json
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: IncrementEvalTemplateUsage :exec
-- Bump usage_count when a template is used (best-effort; the /use endpoint
-- copies scenario_json into a new scenario and bumps this counter).
UPDATE eval_templates
SET usage_count = usage_count + 1, updated_at = NOW()
WHERE template_id = $1 AND deleted_at IS NULL;

-- name: SoftDeleteEvalTemplate :exec
-- Tombstone a user/organization template (builtin templates are not deletable;
-- the handler rejects that before reaching here).
UPDATE eval_templates
SET deleted_at = NOW(), updated_at = NOW()
WHERE template_id = $1 AND deleted_at IS NULL;
