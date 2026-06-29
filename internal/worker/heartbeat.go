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

// HeartbeatStore is the minimal surface the heartbeat needs (a subset of
// WorkerStore). Declared separately so a test can inject a fake without
// implementing the full WorkerStore.
type HeartbeatStore interface {
	BatchHeartbeat(ctx context.Context, workerID string) error
}

// InterruptStore is the cancel-fallback surface the heartbeat needs (a subset of
// WorkerStore). Declared separately so a test can inject a fake. When nil on the
// Heartbeat, the fallback channel is disabled (the main XREAD channel is the
// only cancel path).
type InterruptStore interface {
	ListInterruptedRunsByWorker(ctx context.Context, workerID string) ([]string, error)
}

// Heartbeat refreshes last_heartbeat_time for every running run this worker
// owns, on a ticker. Each tick it ALSO scans for interrupted runs owned by this
// worker and cancels them via the CancelRegistry — the cancel fallback channel:
// if the main XREAD channel missed a cancel signal (Redis blip, goroutine not
// yet started), the run is still cancelled within one heartbeat interval (5s).
// The cronjob reaper (Phase 10) scans for stale heartbeats and resets crashed
// runs; this goroutine keeps live runs from looking stale.
type Heartbeat struct {
	cfg            HeartbeatConfig
	workerID       string
	store          HeartbeatStore
	interruptStore InterruptStore  // nil → fallback disabled
	registry       *CancelRegistry // nil → fallback cannot cancel (no-op)
	metrics        *Metrics        // nil → no cancel_via_heartbeat counter
	logger         *slog.Logger
	lastSuccessN   atomic.Int64 // unix nano of the last successful BatchHeartbeat
}

// NewHeartbeat builds a Heartbeat. A non-positive Interval defaults to 5s. The
// interrupt store + registry + metrics wire the cancel fallback channel; pass
// nil for any of them to disable the fallback (the main XREAD channel is the
// only cancel path).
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

// WithCancelFallback wires the cancel fallback channel: interrupted runs found
// by the heartbeat scan are cancelled via registry, and cancelViaHeartbeat
// counts them. Returns the receiver for chaining.
func (h *Heartbeat) WithCancelFallback(interruptStore InterruptStore, registry *CancelRegistry, metrics *Metrics) *Heartbeat {
	h.interruptStore = interruptStore
	h.registry = registry
	h.metrics = metrics
	return h
}

// Run ticks until ctx is cancelled, calling BatchHeartbeat each tick followed by
// the cancel-fallback scan. A failed heartbeat is WARN-logged and retried next
// tick; it never returns an error (the heartbeat is best-effort — a missed tick
// just means the reaper's window shrinks). Returns nil when ctx is done.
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
			h.cancelFallback(ctx)
		}
	}
}

// cancelFallback scans this worker's interrupted runs and cancels each via the
// registry. This is the cancel fallback channel: a cancel whose Stream entry
// was missed by the main XREAD goroutine still lands within one heartbeat
// interval. Idempotent with the main channel — Cancel is a no-op on a run whose
// fn was already Unregistered (the main channel fired first).
func (h *Heartbeat) cancelFallback(ctx context.Context) {
	if h.interruptStore == nil || h.registry == nil {
		return
	}
	runIDs, err := h.interruptStore.ListInterruptedRunsByWorker(ctx, h.workerID)
	if err != nil {
		if ctx.Err() == nil {
			h.logger.Warn("heartbeat_interrupt_scan_failed", "error", err)
		}
		return
	}
	for _, runID := range runIDs {
		if h.registry.Cancel(runID) {
			h.metrics.CancelViaHeartbeat()
			h.logger.Info("cancel_via_heartbeat", "run_id", runID)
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
