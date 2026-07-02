package cronjobs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// evalShareCleanupTask physically deletes eval share links whose expires_at is
// more than N days in the past. The post-expiry grace window keeps recently-
// expired links around for audit before physical delete; the share access
// endpoint already returns 410 expired once expires_at passes. Idempotent.
func evalShareCleanupTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	tokens, err := store.PurgeExpiredShareLinks(ctx, clampInt32(cfg.ShareLinkPurgeAfterDays))
	if err != nil {
		return fmt.Errorf("purge expired share links: %w", err)
	}
	if n := len(tokens); n > 0 {
		metrics.ShareLinksPurged(n)
		slog.Info("eval_share_cleanup complete", "purged", n)
	}
	return nil
}
