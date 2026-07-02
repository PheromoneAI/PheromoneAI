package cronjobs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// agentPurgeTask physically deletes agents soft-deleted more than N days ago,
// including their non-CASCADE children (runs/run_events/agent_memories), in
// batches of cfg.BatchSize. Each agent is purged in its own transaction (store.
// PurgeAgent); a single agent failure aborts the whole task so the failure is
// visible (K8s failed Job) rather than silently skipped. Idempotent: re-running
// matches 0 rows once all candidates are purged.
func agentPurgeTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	days := clampInt32(cfg.AgentPurgeAfterDays)
	batch := clampInt32(cfg.BatchSize)
	var total int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids, err := store.SelectPurgeableAgents(ctx, days, batch)
		if err != nil {
			return fmt.Errorf("select purgeable agents: %w", err)
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			runs, mems, err := store.PurgeAgent(ctx, id)
			if err != nil {
				return fmt.Errorf("purge agent %s: %w", id, err)
			}
			total++
			metrics.AgentsPurged(1)
			slog.Warn("agent_purged",
				"agent_id", id,
				"removed_runs_count", runs,
				"removed_memories_count", mems,
			)
		}
		if len(ids) < int(batch) {
			break // last partial batch
		}
	}
	if total > 0 {
		slog.Info("agent_purge complete", "purged", total)
	}
	return nil
}
