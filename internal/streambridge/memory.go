package streambridge

import (
	"context"
	"strconv"
	"sync"
)

// MemoryBackend is a single-process Publisher+Subscriber for local dev only.
// It routes events through in-memory channels instead of Redis, so a Worker and
// Gateway in the same process (make dev) can run StreamBridge without a Redis
// container. Multi-pod deployments MUST use the Redis backend — memory events
// do not cross process boundaries.
type MemoryBackend struct {
	mu     sync.Mutex
	runs   map[string]*memRunState
	closed bool
}

// memRunState is one run's in-memory event log + live subscribers.
type memRunState struct {
	events      []StreamEvent // append-only; index == entry id
	subscribers []chan StreamEvent
	cancelSubs  []chan struct{}
	statusSubs  []chan string // a2a_call synchronous waiters (PublishStatus fires these)
	lastStatus  string
	mu          sync.Mutex
}

// compile-time checks: MemoryBackend is both a Publisher and a Subscriber.
var (
	_ Publisher  = (*MemoryBackend)(nil)
	_ Subscriber = (*MemoryBackend)(nil)
)

// NewMemoryBackend builds an empty memory backend.
func NewMemoryBackend() *MemoryBackend {
	return &MemoryBackend{runs: make(map[string]*memRunState)}
}

// getRun returns the run state, creating it on first use. Caller must hold b.mu
// across getRun + use when mutating the run set; per-run mutation takes rs.mu.
func (b *MemoryBackend) getRun(runID string) *memRunState {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs, ok := b.runs[runID]
	if !ok {
		rs = &memRunState{}
		b.runs[runID] = rs
	}
	return rs
}

// Publish appends an event and fans it out to every live subscriber. Entry ids
// are sequential integers ("0", "1", ...) so lastEventID resume works the same
// as the Redis backend.
func (b *MemoryBackend) Publish(_ context.Context, runID, eventType string, data []byte) error {
	rs := b.getRun(runID)
	rs.mu.Lock()
	ev := StreamEvent{EntryID: strconv.Itoa(len(rs.events)), EventType: eventType, Data: data}
	rs.events = append(rs.events, ev)
	subs := append([]chan StreamEvent(nil), rs.subscribers...)
	rs.mu.Unlock()
	b.fanout(subs, ev)
	return nil
}

// PublishEnd appends the end event, fans it out, then closes every subscriber
// channel (the run is over). Mirrors the Redis backend's end-marker semantics.
func (b *MemoryBackend) PublishEnd(_ context.Context, runID string, endData []byte) error {
	rs := b.getRun(runID)
	rs.mu.Lock()
	ev := StreamEvent{EntryID: strconv.Itoa(len(rs.events)), EventType: EventTypeEnd, Data: endData}
	rs.events = append(rs.events, ev)
	subs := rs.subscribers
	rs.subscribers = nil
	rs.mu.Unlock()
	b.fanout(subs, ev)
	for _, ch := range subs {
		close(ch)
	}
	return nil
}

// PublishCancel fires each cancel subscriber once and closes it. It does not
// touch the event log (cancel is control-plane only, same as Redis).
func (b *MemoryBackend) PublishCancel(_ context.Context, runID string) error {
	b.mu.Lock()
	rs, ok := b.runs[runID]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	rs.mu.Lock()
	subs := rs.cancelSubs
	rs.cancelSubs = nil
	rs.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- struct{}{}:
		default:
		}
		close(ch)
	}
	return nil
}

// PublishStatus records the terminal status and fires each status subscriber
// (an a2a_call synchronous waiter) once. Mirrors the Redis backend's
// run:{runID}:status Pub/Sub channel.
func (b *MemoryBackend) PublishStatus(_ context.Context, runID, status string) error {
	rs := b.getRun(runID)
	rs.mu.Lock()
	rs.lastStatus = status
	subs := rs.statusSubs
	rs.statusSubs = nil
	rs.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- status:
		default:
		}
	}
	return nil
}

// SubscribeStatus registers a one-shot status channel for a2a_call synchronous
// waits. PublishStatus (or ctx cancel) fires it once with the terminal status.
// If the run already reached a terminal status, the channel receives it
// immediately (the "poll before subscribe" guard, in-process).
func (b *MemoryBackend) SubscribeStatus(ctx context.Context, runID string) (<-chan string, error) {
	rs := b.getRun(runID)
	ch := make(chan string, 1)
	rs.mu.Lock()
	if rs.lastStatus != "" {
		ch <- rs.lastStatus
		rs.mu.Unlock()
		return ch, nil
	}
	rs.statusSubs = append(rs.statusSubs, ch)
	rs.mu.Unlock()
	go func() {
		<-ctx.Done()
		rs.mu.Lock()
		for i, s := range rs.statusSubs {
			if s == ch {
				rs.statusSubs = append(rs.statusSubs[:i], rs.statusSubs[i+1:]...)
				close(ch)
				break
			}
		}
		rs.mu.Unlock()
	}()
	return ch, nil
}

// Subscribe replays events after lastEventID, registers for live events, and
// returns the receive channel. An empty lastEventID starts from "0". The
// channel closes when PublishEnd fires (or ctx cancels, via a watcher goroutine).
//
// A non-empty lastEventID against a run that was never published returns
// ErrEventLogExpired (mirrors the Redis backend's TTL-expiry check), so the
// gateway can 410 a reconnect to a log that no longer exists.
func (b *MemoryBackend) Subscribe(ctx context.Context, runID, lastEventID string) (<-chan StreamEvent, error) {
	if lastEventID != "" {
		b.mu.Lock()
		_, exists := b.runs[runID]
		b.mu.Unlock()
		if !exists {
			return nil, ErrEventLogExpired
		}
	}
	rs := b.getRun(runID)
	ch := make(chan StreamEvent, 100)

	rs.mu.Lock()
	startIdx := 0
	if lastEventID != "" {
		if n, err := strconv.Atoi(lastEventID); err == nil && n >= 0 {
			startIdx = n + 1
		}
	}
	// Replay buffered events first.
	for i := startIdx; i < len(rs.events); i++ {
		ch <- rs.events[i]
	}
	ended := len(rs.events) > 0 && rs.events[len(rs.events)-1].EventType == EventTypeEnd
	if !ended {
		rs.subscribers = append(rs.subscribers, ch)
	}
	rs.mu.Unlock()

	if ended {
		close(ch)
		return ch, nil
	}

	// Watch ctx so the subscriber goroutine does not leak when the caller
	// abandons the channel without an end event.
	go func() {
		<-ctx.Done()
		rs.mu.Lock()
		// Remove ch from subscribers and close it if still registered.
		for i, s := range rs.subscribers {
			if s == ch {
				rs.subscribers = append(rs.subscribers[:i], rs.subscribers[i+1:]...)
				close(ch)
				break
			}
		}
		rs.mu.Unlock()
	}()
	return ch, nil
}

// SubscribeCancel registers a one-shot cancel channel. PublishCancel (or ctx
// cancel) fires it once and closes it.
func (b *MemoryBackend) SubscribeCancel(ctx context.Context, runID string) (<-chan struct{}, error) {
	rs := b.getRun(runID)
	ch := make(chan struct{}, 1)
	rs.mu.Lock()
	rs.cancelSubs = append(rs.cancelSubs, ch)
	rs.mu.Unlock()
	go func() {
		<-ctx.Done()
		rs.mu.Lock()
		for i, s := range rs.cancelSubs {
			if s == ch {
				rs.cancelSubs = append(rs.cancelSubs[:i], rs.cancelSubs[i+1:]...)
				close(ch)
				break
			}
		}
		rs.mu.Unlock()
	}()
	return ch, nil
}

// Close drops every run state. In-flight channels are not force-closed (the run
// owners own their lifecycle); new Publish/Subscribe after Close is a no-op.
func (b *MemoryBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.runs = nil
	return nil
}

// fanout delivers ev to every subscriber without blocking on a full channel
// (a slow consumer is dropped rather than stalling the publisher).
func (b *MemoryBackend) fanout(subs []chan StreamEvent, ev StreamEvent) {
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}
