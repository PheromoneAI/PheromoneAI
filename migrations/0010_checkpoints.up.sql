-- 0010_checkpoints: eino adk.CheckPointStore backing table.
--
-- The runs/runtime migration (0005) intentionally did NOT create a checkpoints
-- table: its comment said "eino's CheckPointStore manages its own table schema
-- at worker startup". The worker-eino design.md likewise claims the table is
-- "already provided by add-schema-runs-and-runtime" — that is a spec typo; 0005
-- only created runs/threads_meta/run_events/feedback/run_approvals/thread_data/
-- company_config. This migration creates the table the PG CheckPointStore
-- (internal/worker/checkpoint) actually reads and writes.
--
-- eino's adk.CheckPointStore interface is:
--   Get(ctx, checkPointID string) ([]byte, bool, error)
--   Set(ctx, checkPointID string, checkPoint []byte) error
-- The blob is eino-serialized checkpoint state (gob over RunCtx), NOT JSON, so
-- the column is bytea (not jsonb as the design.md text suggests — jsonb would
-- reject the non-JSON binary). The id is the checkpoint id the runner passes
-- via adk.WithCheckPointID (pheromoneai uses thread_id so a resumed thread lands
-- on its prior checkpoint). No FK to runs/threads_meta: a checkpoint may outlive
-- its thread row, and eino manages the lifecycle.

CREATE TABLE checkpoints (
    id         VARCHAR(128) PRIMARY KEY,
    data       BYTEA        NOT NULL,
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  checkpoints            IS 'eino adk.CheckPointStore backing store; id = checkpoint id (pheromoneai uses thread_id), data = gob-serialized checkpoint blob (NOT JSON)';
COMMENT ON COLUMN checkpoints.id          IS 'checkpoint id; pheromoneai passes thread_id via adk.WithCheckPointID so Resume(thread_id) rehydrates the prior turn state';
COMMENT ON COLUMN checkpoints.data        IS 'eino-serialized checkpoint blob (gob); bytea not jsonb because the payload is binary, not JSON';
