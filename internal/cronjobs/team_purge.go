package cronjobs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// teamPurgeTask physically deletes teams soft-deleted more than N days ago,
// but only when no agents still reference the team (agent_purge runs first at
// 04:00 to clear 30-day-soft-deleted agents; team_purge at 04:15 then clears
// teams whose agents are gone). A single DELETE RETURNING matches all eligible
// rows (30-day soft-deleted teams are few); the NOT EXISTS guard skips teams
// with live agents, which retry next run. Idempotent.
func teamPurgeTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	ids, err := store.PurgeSoftDeletedTeams(ctx, clampInt32(cfg.TeamPurgeAfterDays))
	if err != nil {
		return fmt.Errorf("purge soft-deleted teams: %w", err)
	}
	if n := len(ids); n > 0 {
		metrics.TeamsPurged(n)
		slog.Info("team_purge complete", "purged", n)
	}
	return nil
}
