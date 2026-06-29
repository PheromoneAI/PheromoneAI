package worker

import (
	"context"
	"sync"
)

// CancelRegistry maps run_id → the per-run context.CancelFunc, so the heartbeat
// fallback channel can cancel a run by run_id without holding a direct reference
// to its ctx. The main cancel channel (watchCancel) already holds the cancel fn
// directly; the registry exists for the heartbeat goroutine, which scans
// interrupted runs by run_id and needs to look up each one's cancel fn.
//
// Runner.Execute registers on start and unregisters on completion (normal or
// otherwise); the heartbeat calls Cancel for each interrupted run it finds. A
// Cancel call on an unregistered run (already finished, or never tracked) is a
// no-op — this is the idempotency guarantee between the main and fallback
// channels: whichever fires first Unregisters, and the other's Cancel finds
// nothing.
type CancelRegistry struct {
	mu sync.RWMutex
	m  map[string]context.CancelFunc
}

// NewCancelRegistry builds an empty registry.
func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{m: make(map[string]context.CancelFunc)}
}

// Register associates runID with cancel. A re-register for an in-flight runID
// (should not happen — Execute is per-run) replaces the entry.
func (r *CancelRegistry) Register(runID string, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[runID] = cancel
}

// Cancel invokes the cancel fn for runID if one is registered. Returns true when
// a fn was found and called. It does NOT Unregister — Runner.Execute's defer
// owns the lifecycle, so a cancel followed by the run winding down cleans up
// exactly once. A second Cancel for the same runID (after Execute finished and
// Unregistered) returns false.
func (r *CancelRegistry) Cancel(runID string) bool {
	r.mu.RLock()
	cancel, ok := r.m[runID]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// Unregister removes runID. Safe to call when the entry is already gone (the
// run ended and was never cancelled, or Cancel ran but Execute's defer also
// fires). Idempotent.
func (r *CancelRegistry) Unregister(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, runID)
}
