package worker

import (
	"context"
	"sync"
	"testing"
)

// Scenario: Register → Cancel → Unregister lifecycle.
func TestCancelRegistry_RegisterCancelUnregister(t *testing.T) {
	r := NewCancelRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r.Register("run-1", cancel)
	if !r.Cancel("run-1") {
		t.Fatal("Cancel returned false for a registered run")
	}
	if ctx.Err() == nil {
		t.Fatal("Cancel did not invoke the cancel fn (ctx not cancelled)")
	}
	r.Unregister("run-1")
	// After Unregister, a second Cancel finds nothing.
	if r.Cancel("run-1") {
		t.Fatal("Cancel returned true after Unregister, want false")
	}
}

// Scenario: Cancel on an unknown run is a no-op (returns false, does not panic).
func TestCancelRegistry_UnknownRunNoop(t *testing.T) {
	r := NewCancelRegistry()
	if r.Cancel("never-registered") {
		t.Fatal("Cancel returned true for an unregistered run, want false")
	}
}

// Scenario: Unregister is idempotent (safe to call twice).
func TestCancelRegistry_UnregisterIdempotent(t *testing.T) {
	r := NewCancelRegistry()
	_, cancel := context.WithCancel(context.Background())
	r.Register("run-2", cancel)
	r.Unregister("run-2")
	r.Unregister("run-2") // must not panic
}

// Scenario: concurrent Register/Cancel/Unregister do not race.
func TestCancelRegistry_ConcurrentSafe(t *testing.T) {
	r := NewCancelRegistry()
	const n = 100
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, cancel := context.WithCancel(context.Background())
			r.Register("run", cancel)
			r.Cancel("run")
			r.Unregister("run")
		}(i)
	}
	wg.Wait()
}
