package cronjobs

import (
	"context"
	"log/slog"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// Task is one scheduled maintenance job. Run executes the task body (assumed
// already guarded by the advisory lock held by the Runner); it returns an error
// to fail the cronjob (exit 1, K8s sees a failed Job).
type Task struct {
	Name   string
	LockID int64
	Run    func(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error
}

// heartbeatTask resets stale running runs to pending (worker_heartbeat_timeout).
// A single UPDATE matches every stale row (no batching needed: the heartbeat
// index keeps it cheap and the row count is bounded by in-flight concurrency).
// Idempotent: re-running once no rows match returns 0 reset.
func heartbeatTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	seconds := float64(cfg.WorkerHeartbeatTimeoutSeconds)
	ids, err := store.ResetStaleRunningRuns(ctx, seconds)
	if err != nil {
		return err
	}
	if n := len(ids); n > 0 {
		metrics.RunsReset(n)
		slog.Info("worker_heartbeat_timeout reset stale runs", "count", n)
	}
	return nil
}
