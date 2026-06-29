package worker

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// HeartbeatConfig tunes the heartbeat goroutine. Interval is the refresh cadence
// (5s default); a DB blip is WARN-logged and retried next tick, never stopping
// the heartbeat.
type HeartbeatConfig struct {
	Interval time.Duration
}

// Heartbeat refreshes last_heartbeat_time for every running run this worker
// owns, on a ticker. The cronjob reaper (Phase 10) scans for stale heartbeats
// and resets crashed runs; this goroutine keeps live runs from looking stale.
type Heartbeat struct {
	cfg          HeartbeatConfig
	workerID     string
	store        HeartbeatStore
	logger       *slog.Logger
	lastSuccessN atomic.Int64 // unix nano of the last successful BatchHeartbeat
}

// HeartbeatStore is the minimal surface the heartbeat needs (a subset of
// WorkerStore). Declared separately so a test can inject a fake without
// implementing the full WorkerStore.
type HeartbeatStore interface {
	BatchHeartbeat(ctx context.Context, workerID string) error
}

// NewHeartbeat builds a Heartbeat. A non-positive Interval defaults to 5s.
func NewHeartbeat(cfg HeartbeatConfig, workerID string, store HeartbeatStore) *Heartbeat {
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Second
	}
	return &Heartbeat{
		cfg:      cfg,
		workerID: workerID,
		store:    store,
		logger:   slog.Default(),
	}
}

// Run ticks until ctx is cancelled, calling BatchHeartbeat each tick. A failed
// heartbeat is WARN-logged and retried next tick; it never returns an error
// (the heartbeat is best-effort — a missed tick just means the reaper's window
// shrinks). Returns nil when ctx is done.
func (h *Heartbeat) Run(ctx context.Context) error {
	ticker := time.NewTicker(h.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := h.store.BatchHeartbeat(ctx, h.workerID); err != nil {
				// ctx cancellation during heartbeat is expected on shutdown;
				// only a real DB error is worth a WARN.
				if ctx.Err() == nil {
					h.logger.Warn("heartbeat_failed", "error", err)
				}
				continue
			}
			h.lastSuccessN.Store(time.Now().UnixNano())
		}
	}
}

// LastTick returns the wall-clock time of the last successful heartbeat, for
// the /metrics gauge. Zero before the first success.
func (h *Heartbeat) LastTick() time.Time {
	n := h.lastSuccessN.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}
