-- eval_runs queries (add-eval-system).
-- Three tables form the eval run model:
--   eval_runs         one evaluation run (scenario+agent snapshot + aggregates)
--   eval_run_results  one row per test_case (UNIQUE eval_run_id, test_index)
--   eval_step_results one row per step within a test_case (UNIQUE result_id, step_order)
-- status enums (migration 0006):
--   eval_runs        pending/running/completed/failed/cancelled
--   eval_run_results pending/running/passed/failed/error
--   eval_step_results pending/running/passed/failed/error
-- NOTE: eval_runs uses 'completed' (NOT 'success') per the 0006 CHECK constraint;
-- the spec/design text that says "status='success'" is a typo — the store maps
-- the worker's StatusSuccess to 'completed' at the boundary.

-- name: CreateEvalRun :one
-- Insert an eval_runs row at status='pending'. snapshot_config freezes the
-- scenario+agent config at run start (evals must be reproducible against the
-- config that was tested). total_test_cases is set up front from var_sets
-- expansion; passed/failed counters are zero until the run aggregates.
INSERT INTO eval_runs (
    eval_run_id, scenario_id, agent_id, snapshot_config, status,
    total_test_cases, total_steps, created_by
) VALUES (
    $1, $2, $3, $4, 'pending',
    $5, $6, $7
)
RETURNING *;

-- name: GetEvalRun :one
-- Fetch an eval run by id. No rows → eval_run_not_found (404). Unscoped by
-- status (a cancelled/failed run is still readable for its partial results).
SELECT * FROM eval_runs WHERE eval_run_id = $1;

-- name: GetEvalRunAgentID :one
-- Resolve the agent an eval run belongs to (for RBAC on cancel/SSE/detail). The
-- handler re-resolves rather than trusting URL context (same pattern as join).
SELECT agent_id FROM eval_runs WHERE eval_run_id = $1;

-- name: MarkEvalRunRunning :exec
-- Transition pending → running when the Worker picks up the trigger run and
-- hands off to the eval Engine. started_at stamped now.
UPDATE eval_runs
SET status = 'running', started_at = NOW()
WHERE eval_run_id = $1 AND status = 'pending';

-- name: MarkEvalRunCancelled :exec
-- Terminal cancel: ctx cancellation aborts the Engine between test_cases. The
-- Engine calls this before returning so the row reflects the abort.
UPDATE eval_runs
SET status = 'cancelled', completed_at = NOW(), error_message = $2
WHERE eval_run_id = $1 AND status IN ('pending','running');

-- name: FinalizeEvalRun :exec
-- Write the aggregated counters + terminal status on Engine completion. The
-- caller passes the computed aggregates + final status ('completed' on success,
-- 'failed' if the run errored). WHERE status='running' prevents overwriting a
-- concurrent cancel.
UPDATE eval_runs
SET status = $2,
    passed_test_cases = $3,
    failed_test_cases = $4,
    error_test_cases = $5,
    passed_steps = $6,
    failed_steps = $7,
    total_tokens = $8,
    total_duration_ms = $9,
    avg_latency_ms = $10,
    completed_at = NOW(),
    error_message = $11
WHERE eval_run_id = $1 AND status = 'running';

-- name: ListEvalRunsByAgent :many
-- Page + optional status filter for GET /api/agents/{name}/eval/runs. Newest
-- first. status filter empty string → all.
SELECT * FROM eval_runs
WHERE agent_id = $1
  AND (sqlc.arg('status')::text = '' OR status = sqlc.arg('status')::text)
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: CountEvalRunsByAgent :one
-- Total count for the list pagination envelope.
SELECT count(*) FROM eval_runs
WHERE agent_id = $1
  AND (sqlc.arg('status')::text = '' OR status = sqlc.arg('status')::text);

-- ===========================================================================
-- eval_run_results: one row per test_case.

-- name: CreateEvalRunResult :one
-- Insert one test_case result row at status='pending'. Called up front for each
-- expanded test_case (the handler inserts N rows in one tx with the eval_run +
-- trigger runs row). input_vars is the per-test-case variable map.
INSERT INTO eval_run_results (
    result_id, eval_run_id, test_index, input_vars
) VALUES (
    $1, $2, $3, $4
)
RETURNING *;

-- name: UpdateEvalRunResult :exec
-- Write a test_case's outcome after its steps complete. status is passed/failed/
-- error; thread_id records the eval thread that executed this test_case; step +
-- token + duration counters are aggregated from step_results by the Engine.
UPDATE eval_run_results
SET status = $2,
    total_steps = $3,
    passed_steps = $4,
    failed_steps = $5,
    total_tokens = $6,
    duration_ms = $7,
    thread_id = $8,
    started_at = COALESCE(started_at, NOW()),
    completed_at = NOW()
WHERE result_id = $1;

-- name: GetEvalRunResults :many
-- All test_case results for a run, ordered by test_index. Backs the detail +
-- compare endpoints.
SELECT * FROM eval_run_results
WHERE eval_run_id = $1
ORDER BY test_index ASC;

-- ===========================================================================
-- eval_step_results: one row per step within a test_case.

-- name: CreateEvalStepResult :one
-- Insert a placeholder step row at status='pending'. Called up front for each
-- (test_case, step) pair. step_order is 0-based within the test_case.
INSERT INTO eval_step_results (
    step_result_id, result_id, step_order, step_description, user_message
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: UpdateEvalStepResult :exec
-- Fill in a step's observed outcome after execution. tool_calls_json holds the
-- ToolCallEvent list; ai_output the assistant text; assertion_results the
-- AssertionResult list; llm_judge_scores the dimension→score map. status is
-- passed/failed/error derived from assertion outcomes. started_at stamped if
-- unset.
UPDATE eval_step_results
SET status = $2,
    tool_calls_json = $3,
    ai_output = $4,
    input_tokens = $5,
    output_tokens = $6,
    total_tokens = $7,
    latency_ms = $8,
    llm_judge_scores = $9,
    assertion_results = $10,
    error_message = $11,
    started_at = COALESCE(started_at, NOW()),
    completed_at = NOW()
WHERE step_result_id = $1;

-- name: GetEvalStepResultsByResult :many
-- Steps for one test_case result, ordered by step_order.
SELECT * FROM eval_step_results
WHERE result_id = $1
ORDER BY step_order ASC;

-- name: GetEvalStepResultsByRun :many
-- All step results across all test_cases of a run (joined through
-- eval_run_results), ordered by test_index then step_order. Backs the detail
-- endpoint's per-step breakdown and the compare alignment.
SELECT s.* FROM eval_step_results s
JOIN eval_run_results r ON r.result_id = s.result_id
WHERE r.eval_run_id = $1
ORDER BY r.test_index ASC, s.step_order ASC;
