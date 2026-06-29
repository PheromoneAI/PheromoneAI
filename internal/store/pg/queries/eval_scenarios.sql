-- eval_scenarios queries (add-eval-system).
-- A scenario is one Agent's test definition: steps_json (ordered steps +
-- assertions) + var_sets (per-test-case variables) + eval_config (judge model,
-- parallelism). steps_json/var_sets/eval_config are JSONB (whole-replace edit
-- semantics — only "pull all by scenario" query path, no per-step SQL). Soft-
-- deleted via deleted_at. agent_id is FK CASCADE (agent deletion removes
-- scenarios). template_id has NO FK (template may outlive the scenario).

-- name: CreateEvalScenario :one
-- Insert a scenario row. template_id is nullable (NULL when created from
-- scratch, set when derived from a template via /use). eval_config/var_sets
-- default to '{}'/'[]' at the DB layer; the store passes explicit JSONB.
INSERT INTO eval_scenarios (
    scenario_id, agent_id, name, description, template_id, eval_config, var_sets, steps_json, created_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING *;

-- name: GetEvalScenario :one
-- Fetch a live (non-deleted) scenario by id. No rows → scenario_not_found (404).
SELECT * FROM eval_scenarios
WHERE scenario_id = $1 AND deleted_at IS NULL;

-- name: GetEvalScenarioAgentID :one
-- Resolve the agent a scenario belongs to (for RBAC + eval-run start). Unscoped
-- by deleted_at so a tombstoned scenario still resolves its agent for the
-- "deleted scenario referenced by an in-flight run" edge case. No rows → not
-- found.
SELECT agent_id FROM eval_scenarios WHERE scenario_id = $1;

-- name: ListEvalScenariosByAgent :many
-- List live scenarios for an agent, newest first. Backs GET
-- /api/agents/{name}/eval/scenarios.
SELECT * FROM eval_scenarios
WHERE agent_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC;

-- name: UpdateEvalScenario :one
-- Whole-replace update of the editable JSONB + name/description. eval_config/
-- var_sets/steps_json are rewritten wholesale (no per-key patch). updated_at
-- bumped. WHERE deleted_at IS NULL prevents editing a tombstoned scenario.
UPDATE eval_scenarios
SET name = $2, description = $3, eval_config = $4, var_sets = $5, steps_json = $6, updated_at = NOW()
WHERE scenario_id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteEvalScenario :exec
-- Tombstone a scenario. A deleted scenario is invisible to list/get but its
-- eval_runs persist (eval_runs.scenario_id FK is CASCADE on the hard delete,
-- which never happens in v0.1 — soft delete only).
UPDATE eval_scenarios
SET deleted_at = NOW(), updated_at = NOW()
WHERE scenario_id = $1 AND deleted_at IS NULL;

-- name: DuplicateEvalScenario :one
-- Copy a scenario to a new id (optionally renamed). Used by the duplicate
-- endpoint and by template /use (which copies template.scenario_json into a new
-- scenario). The caller supplies the new scenario_id + name + agent_id +
-- created_by; the JSONB columns are copied verbatim from the source so the
-- duplicate is self-contained.
INSERT INTO eval_scenarios (
    scenario_id, agent_id, name, description, template_id, eval_config, var_sets, steps_json, created_by
)
SELECT $1, $2, $3, description, template_id, eval_config, var_sets, steps_json, $4
FROM eval_scenarios
WHERE eval_scenarios.scenario_id = $5 AND deleted_at IS NULL
RETURNING *;
