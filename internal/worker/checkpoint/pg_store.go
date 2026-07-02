// Package checkpoint implements eino's adk.CheckPointStore against Postgres.
// The worker's adk runner uses it to persist turn state so an interrupted run
// can Resume from where it left off (HITL approval, cancel-with-checkpoint).
//
// The store is a thin wrapper over the sqlc-generated UpsertCheckpoint /
// GetCheckpoint queries: Set UPSERTs the gob-serialized blob eino hands us; Get
// reads it back, mapping pgx.ErrNoRows to (nil, false, nil) so eino treats a
// missing checkpoint as "start fresh" rather than an error. DB errors are
// passed straight to the runner, which fails the run — a checkpoint write/read
// failure means the run cannot be safely resumed.
package checkpoint

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// PGStore implements adk.CheckPointStore over the checkpoints table (migration
// 0010). The id eino passes (the value the runner set via adk.WithCheckPointID)
// is the primary key; pheromoneai uses thread_id so a resumed thread rehydrates
// its prior turn state.
type PGStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewPGStore builds a CheckPointStore over the given pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool, q: gen.New(pool)}
}

// Set UPSERTs the checkpoint blob. eino calls this repeatedly as a turn
// progresses (the blob is the full accumulated state); ON CONFLICT keeps only
// the latest. A DB error is returned to the runner, which fails the run.
func (s *PGStore) Set(ctx context.Context, checkPointID string, checkPoint []byte) error {
	return s.q.UpsertCheckpoint(ctx, gen.UpsertCheckpointParams{
		ID:   checkPointID,
		Data: checkPoint,
	})
}

// Get reads the checkpoint blob. No row → (nil, false, nil) so eino starts a
// fresh turn; any other DB error → (nil, false, err) so the runner fails the
// run rather than silently restarting from scratch.
func (s *PGStore) Get(ctx context.Context, checkPointID string) ([]byte, bool, error) {
	data, err := s.q.GetCheckpoint(ctx, checkPointID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}
