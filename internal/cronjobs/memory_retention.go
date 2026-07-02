package cronjobs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// memoryRetentionTask prunes fact memories three ways:
//  1. count — keep only the top-N facts per (uid, agent_id) by confidence/recency;
//  2. age   — drop low-confidence facts not accessed within the age window;
//  3. explicit — drop any memory whose expires_at has passed.
//
// Each step is a single statement (the count step's over-cap ids are selected
// then batch-deleted via DeleteMemoriesByIDs). A step error aborts the task so
// the failure is visible. Idempotent: re-running matches 0 rows.
func memoryRetentionTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	// (a) count cap.
	overCapIDs, err := store.PruneFactsByCount(ctx, clampInt32(cfg.MemoryMaxPerUserAgent))
	if err != nil {
		return fmt.Errorf("prune facts by count: %w", err)
	}
	if len(overCapIDs) > 0 {
		if err := store.DeleteMemoriesByIDs(ctx, overCapIDs); err != nil {
			return fmt.Errorf("delete over-cap facts: %w", err)
		}
		metrics.MemoriesPruned("count", len(overCapIDs))
		slog.Info("memory_retention pruned by count", "count", len(overCapIDs))
	}

	// (b) age.
	agedIDs, err := store.PruneFactsByAge(ctx, cfg.MemoryMinConfidence, clampInt32(cfg.MemoryAgeDays))
	if err != nil {
		return fmt.Errorf("prune facts by age: %w", err)
	}
	if n := len(agedIDs); n > 0 {
		metrics.MemoriesPruned("age", n)
		slog.Info("memory_retention pruned by age", "count", n)
	}

	// (c) explicit expiry.
	expiredIDs, err := store.PruneExpiredMemories(ctx)
	if err != nil {
		return fmt.Errorf("prune expired memories: %w", err)
	}
	if n := len(expiredIDs); n > 0 {
		metrics.MemoriesPruned("explicit", n)
		slog.Info("memory_retention pruned expired", "count", n)
	}
	return nil
}
