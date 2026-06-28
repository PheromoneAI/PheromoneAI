-- 0006_eval_and_channels.down: reverse-dependency DROP.
--
-- Drop children before parents following the CASCADE chain:
--   channel_routes -> platform_channels / agents
--   eval_share_links -> eval_runs
--   eval_step_results -> eval_run_results -> eval_runs -> eval_scenarios -> agents
--   eval_templates (leaf, referenced by eval_scenarios.template_id with NO FK)
-- Indexes, CHECK and UNIQUE constraints drop implicitly with their tables.
-- 0005-and-prior tables (runs, agents, ...) are untouched.

DROP TABLE IF EXISTS channel_routes;
DROP TABLE IF EXISTS platform_channels;
DROP TABLE IF EXISTS eval_share_links;
DROP TABLE IF EXISTS eval_step_results;
DROP TABLE IF EXISTS eval_run_results;
DROP TABLE IF EXISTS eval_runs;
DROP TABLE IF EXISTS eval_scenarios;
DROP TABLE IF EXISTS eval_templates;
