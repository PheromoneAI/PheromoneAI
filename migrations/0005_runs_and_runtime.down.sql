-- 0005_runs_and_runtime.down: reverse-dependency DROP.
--
-- Drop children before parents. None of these tables carry FKs to each other
-- (all FK-less by design — see up.sql header), so the order only needs to drop
-- everything created by 0005 without touching 0004-and-prior tables. We still
-- follow a logical dependency order for clarity. Indexes and CHECK constraints
-- drop implicitly with their tables.

DROP TABLE IF EXISTS company_config;
DROP TABLE IF EXISTS thread_data;
DROP TABLE IF EXISTS run_approvals;
DROP TABLE IF EXISTS feedback;
DROP TABLE IF EXISTS run_events;
DROP TABLE IF EXISTS threads_meta;
DROP TABLE IF EXISTS runs;
