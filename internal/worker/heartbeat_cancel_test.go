package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// interruptStore is a fake InterruptStore returning a fixed set of runIDs.
type interruptStore struct {
	mu      atomic.Int64
	runIDs  []string
	listErr error
}

func (s *interruptStore) ListInterruptedRunsByWorker(_ context.Context, _ string) ([]string, error) {
	s.mu.Add(1)
	return s.runIDs, s.listErr
}

func (s *interruptStore) calls() int64 { return s.mu.Load() }

// Scenario: heartbeat ticker scans interrupted runs and cancels each via the
// registry (the cancel fallback channel).
func TestHeartbeat_CancelFallbackCancelsInterruptedRuns(t *testing.T) {
	store := &hbStore{}
	interrupts := &interruptStore{runIDs: []string{"run-a", "run-b"}}
	registry := NewCancelRegistry()

	// Register two runs with cancel fns we can observe.
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()
	registry.Register("run-a", cancelA)
	registry.Register("run-b", cancelB)

	hb := NewHeartbeat(HeartbeatConfig{Interval: 5 * time.Millisecond}, "w1", store).
		WithCancelFallback(interrupts, registry, nil)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hb.Run(ctx) }()
	// Wait for the fallback scan to cancel BOTH runs. A single ListInterruptedRunsByWorker
	// call returns both ids, but the scan may be mid-iteration when observed, so wait
	// on the actual cancel effect rather than the call count.
	waitFor(t, func() bool { return ctxA.Err() != nil && ctxB.Err() != nil }, time.Second)
	cancel()

	if ctxA.Err() == nil {
		t.Fatal("fallback did not cancel run-a")
	}
	if ctxB.Err() == nil {
		t.Fatal("fallback did not cancel run-b")
	}
}

// Scenario: without WithCancelFallback, the heartbeat never scans (fallback
// disabled) — the main XREAD channel is the only cancel path.
func TestHeartbeat_FallbackDisabledByDefault(t *testing.T) {
	store := &hbStore{}
	interrupts := &interruptStore{runIDs: []string{"run-a"}}
	hb := NewHeartbeat(HeartbeatConfig{Interval: 5 * time.Millisecond}, "w1", store)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hb.Run(ctx) }()
	time.Sleep(30 * time.Millisecond)
	cancel()

	if interrupts.calls() != 0 {
		t.Fatalf("fallback scanned %d times when disabled, want 0", interrupts.calls())
	}
}

// Scenario: a ListInterruptedRunsByWorker error is WARN-logged and does not stop
// the heartbeat; the next tick retries.
func TestHeartbeat_FallbackScanErrorRetries(t *testing.T) {
	store := &hbStore{}
	interrupts := &interruptStore{runIDs: nil, listErr: errors.New("db blip")}
	hb := NewHeartbeat(HeartbeatConfig{Interval: 5 * time.Millisecond}, "w1", store).
		WithCancelFallback(interrupts, NewCancelRegistry(), nil)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hb.Run(ctx) }()
	// Despite the scan error, the heartbeat keeps ticking (BatchHeartbeat still
	// runs and the scan is retried).
	waitFor(t, func() bool { return interrupts.calls() >= 2 }, time.Second)
	cancel()
}
