-- 0012_eval_runs_error_message (down): remove the error_message column.

ALTER TABLE eval_runs DROP COLUMN error_message;
