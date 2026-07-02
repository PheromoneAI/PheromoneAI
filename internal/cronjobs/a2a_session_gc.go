package cronjobs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// a2aSessionGCTask clears eino checkpoint blobs for a2a sessions (source='a2a',
// a2a_session_id non-null, 'a2a-session-' prefix) not updated in N days. The
// runs rows are kept as audit (agent_purge owns their longer lifecycle); only
// the checkpoint blobs (which can be KB-MB each) are reclaimed. Batches of
// cfg.BatchSize per scan iteration. Idempotent.
//
// Note: the spec delta's metadata_json->>'a2a_task'='true' predicate is a typo
// — a2a runs never write that key. CreateA2ARun hardcodes source='a2a' (migration
// 0005 CHECK), so the candidate scan filters on source='a2a' + a2a_session_id
// IS NOT NULL, backed by ix_runs_a2a_session.
func a2aSessionGCTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	days := clampInt32(cfg.A2ASessionGCAfterDays)
	batch := clampInt32(cfg.BatchSize)
	var total int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		threads, err := store.SelectStaleA2ASessions(ctx, days, batch)
		if err != nil {
			return fmt.Errorf("select stale a2a sessions: %w", err)
		}
		if len(threads) == 0 {
			break
		}
		for _, tid := range threads {
			if err := store.DeleteCheckpoint(ctx, tid); err != nil {
				return fmt.Errorf("delete checkpoint for session %s: %w", tid, err)
			}
			total++
		}
		metrics.A2ASessionsCleared(len(threads))
		if len(threads) < int(batch) {
			break // last partial batch
		}
	}
	if total > 0 {
		slog.Info("a2a_session_gc complete", "cleared", total)
	}
	return nil
}
