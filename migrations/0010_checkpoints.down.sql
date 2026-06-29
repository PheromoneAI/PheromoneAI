-- Revert 0010: drop the eino CheckPointStore backing table.
--
-- Any persisted checkpoint state is discarded; in-flight interrupted runs can
-- no longer Resume (they re-run from scratch). Safe because checkpoints are
-- pure cache of execution state, not durable business data.

DROP TABLE IF EXISTS checkpoints;
