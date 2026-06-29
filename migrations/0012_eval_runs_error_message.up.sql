-- 0012_eval_runs_error_message: add error_message to eval_runs.
--
-- The eval engine (add-eval-system) writes the terminal failure reason to
-- eval_runs.error_message when a run fails (spec task 1.3: "写 eval_runs
-- .error_message + status=failed"). migration 0006 created the eval_runs table
-- WITHOUT this column — a schema gap relative to the spec. This migration adds
-- it as a nullable TEXT column (NULL on success/cancel). The down migration
-- drops it; no data is lost because the column only holds transient error text.
--
-- This is the only schema change in add-eval-system; the 6 eval tables
-- themselves (0006) and the 3 seed templates (0007) already exist.

ALTER TABLE eval_runs ADD COLUMN error_message TEXT;

COMMENT ON COLUMN eval_runs.error_message IS 'terminal failure reason; NULL on success/cancel';
