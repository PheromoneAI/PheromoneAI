-- checkpoints queries (add-worker-with-eino).
-- Backs the PG implementation of eino's adk.CheckPointStore (Get/Set). The
-- table is created by migration 0010 (NOT 0005 — that migration's comment said
-- eino self-manages the schema; the design.md claim that 0005 provides it is a
-- typo). data is bytea because eino's checkpoint blob is gob-serialized binary,
-- not JSON. id is the checkpoint id the runner passes via
-- adk.WithCheckPointID (pheromoneai uses thread_id).

-- name: UpsertCheckpoint :exec
-- Insert or overwrite a checkpoint. eino calls Set repeatedly as a turn
-- progresses (the blob is the full accumulated state), so ON CONFLICT DO
-- UPDATE keeps only the latest. updated_at tracks the last write.
INSERT INTO checkpoints (id, data, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (id) DO UPDATE
SET data = EXCLUDED.data, updated_at = NOW();

-- name: GetCheckpoint :one
-- Read a checkpoint blob. No row → pgx.ErrNoRows, which the PGStore maps to
-- (nil, false, nil) so eino treats it as "no prior state, start fresh" rather
-- than an error.
SELECT data FROM checkpoints WHERE id = $1;
