package worker

import (
	"context"
	"log/slog"
)

// CancelSubscriber is the minimal streambridge.Subscriber surface the cancel
// monitor needs. Declared separately (consumer-side) so worker does not import
// streambridge directly and a test can inject a fake.
type CancelSubscriber interface {
	SubscribeCancel(ctx context.Context, runID string) (<-chan struct{}, error)
}

// CancelMonitor watches the run's cancel channel and cancels the local context
// when a cancel signal arrives, so the eino runner exits promptly. The runner
// builds one per Execute call, runs Watch in a goroutine, and calls Stop when
// the run ends (normal or otherwise) to release the subscription goroutine.
type CancelMonitor struct {
	sub     CancelSubscriber
	runID   string
	metrics *Metrics
	logger  *slog.Logger
}

// NewCancelMonitor builds a CancelMonitor for one run. metrics may be nil.
func NewCancelMonitor(sub CancelSubscriber, runID string, metrics *Metrics) *CancelMonitor {
	return &CancelMonitor{sub: sub, runID: runID, metrics: metrics, logger: slog.Default()}
}

// Watch subscribes to the cancel channel and, on signal, invokes cancel to stop
// the local context (which the eino runner observes) and records the
// cancel_via_stream metric (the main XREAD channel delivered the signal). It
// returns when ctx is cancelled (run ended) OR a cancel signal arrives (after
// calling cancel). The caller runs this in a goroutine and defers cancel + a
// Wait/Stop.
//
// SubscribeCancel is best-effort: if it errors (Redis down), the monitor gives
// up gracefully — the run still executes, it just cannot be cancelled mid-flight
// via the streambridge channel (the heartbeat-reaper remains the backstop).
func (m *CancelMonitor) Watch(ctx context.Context, cancel context.CancelFunc) {
	ch, err := m.sub.SubscribeCancel(ctx, m.runID)
	if err != nil {
		// Redis unavailable: log and return; the run proceeds without cancel
		// subscription. The reaper is the backstop.
		m.logger.Warn("cancel_subscribe_failed", "run_id", m.runID, "error", err)
		return
	}
	select {
	case <-ctx.Done():
		// Run ended (success/fail/timeout) — nothing to cancel.
	case <-ch:
		m.logger.Info("cancel_received", "run_id", m.runID)
		m.metrics.CancelViaStream()
		cancel()
	}
}
