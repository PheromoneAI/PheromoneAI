//go:build integration

package streambridge_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// drainAll reads every event from ch until it closes or the deadline passes,
// returning the collected events.
func drainAll(t *testing.T, ch <-chan streambridge.StreamEvent, timeout time.Duration) []streambridge.StreamEvent {
	t.Helper()
	var out []streambridge.StreamEvent
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-deadline:
			t.Fatalf("drainAll timed out after %v with %d events", timeout, len(out))
			return out
		}
	}
}

func newPubSub(t *testing.T, metrics *streambridge.Metrics) (*streambridge.RedisPublisher, *streambridge.RedisSubscriber) {
	t.Helper()
	rdb := newRedisClient(t)
	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 5 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, metrics)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pub.Close() })
	sub, err := streambridge.NewRedisSubscriber(rdb, streambridge.SubscriberConfig{
		ReconnectMaxAttempts: 3, ReconnectBaseDelay: 10 * time.Millisecond,
		ReconnectMaxDelay: 40 * time.Millisecond, PGFallbackInterval: 200 * time.Millisecond,
	}, nil, metrics)
	require.NoError(t, err)
	return pub, sub
}

func TestSubscriber_ReceivesPublishedEvents(t *testing.T) {
	ctx := context.Background()
	pub, sub := newPubSub(t, nil)

	const runID = "run-sub-1"
	// Publish 3 events, then end.
	for i := 0; i < 3; i++ {
		require.NoError(t, pub.Publish(ctx, runID, "token", []byte("t")))
	}
	require.NoError(t, pub.PublishEnd(ctx, runID, []byte(`{}`)))

	ch, err := sub.Subscribe(ctx, runID, "")
	require.NoError(t, err)
	events := drainAll(t, ch, 2*time.Second)

	// Expect 3 tokens + 1 end = 4 events, in order, channel closed.
	require.Len(t, events, 4)
	require.Equal(t, "token", events[0].EventType)
	require.Equal(t, "token", events[2].EventType)
	require.Equal(t, "end", events[3].EventType)
	require.NotEmpty(t, events[0].EntryID)
}

func TestSubscriber_LastEventIDResume(t *testing.T) {
	ctx := context.Background()
	pub, sub := newPubSub(t, nil)

	const runID = "run-sub-2"
	// Publish 5 events, then end.
	for i := 0; i < 5; i++ {
		require.NoError(t, pub.Publish(ctx, runID, "token", []byte("t")))
	}
	require.NoError(t, pub.PublishEnd(ctx, runID, []byte(`{}`)))

	// First subscribe from 0-0 to discover the second entry's id.
	ch, err := sub.Subscribe(ctx, runID, "")
	require.NoError(t, err)
	all := drainAll(t, ch, 2*time.Second)
	require.Len(t, all, 6) // 5 tokens + end

	// Resume from the second entry's id; should get entries 3..5 + end = 4.
	secondID := all[1].EntryID
	ch2, err := sub.Subscribe(ctx, runID, secondID)
	require.NoError(t, err)
	resumed := drainAll(t, ch2, 2*time.Second)
	require.Len(t, resumed, 4, "resume from entry 2 should yield entries 3,4,5,end")
	// First resumed entry's id must be strictly greater than the resume point.
	require.Greater(t, resumed[0].EntryID, secondID)
	require.Equal(t, "end", resumed[3].EventType)
}

func TestSubscriber_DoubleWakeNoLoss(t *testing.T) {
	// Publish BEFORE subscribing, then more AFTER. The post-subscribe XREAD +
	// Pub/Sub wake-up must deliver both batches without loss.
	ctx := context.Background()
	pub, sub := newPubSub(t, nil)

	const runID = "run-sub-3"
	for i := 0; i < 2; i++ {
		require.NoError(t, pub.Publish(ctx, runID, "token", []byte("early")))
	}
	// Give the flush a beat to land in the stream.
	time.Sleep(30 * time.Millisecond)

	ch, err := sub.Subscribe(ctx, runID, "")
	require.NoError(t, err)

	// Publish 2 more after subscribe.
	for i := 0; i < 2; i++ {
		require.NoError(t, pub.Publish(ctx, runID, "token", []byte("late")))
	}
	require.NoError(t, pub.PublishEnd(ctx, runID, []byte(`{}`)))

	events := drainAll(t, ch, 2*time.Second)
	require.Len(t, events, 5, "2 early + 2 late + 1 end")
	require.Equal(t, "end", events[4].EventType)
}

func TestSubscriber_SubscribeCancelReceivesSignal(t *testing.T) {
	ctx := context.Background()
	pub, sub := newPubSub(t, nil)

	const runID = "run-sub-cancel"
	cancelCh, err := sub.SubscribeCancel(ctx, runID)
	require.NoError(t, err)

	// SubscribeCancel XREADs from "0" (the stream's start), so a cancel issued
	// before or after the call is delivered — the Stream is durable. Ordering
	// still requires publish after subscribe so the goroutine is running.
	require.NoError(t, pub.PublishCancel(ctx, runID))

	select {
	case _, ok := <-cancelCh:
		require.True(t, ok, "cancel channel should fire once")
	case <-time.After(time.Second):
		t.Fatal("SubscribeCancel did not fire within 1s")
	}
	// Channel should close after firing.
	_, ok := <-cancelCh
	require.False(t, ok, "cancel channel should close after firing once")
}

// fakeStatusChecker is a stub RunStatusChecker for the PG-fallback test.
type fakeStatusChecker struct {
	status string
	err    error
	calls  int32
}

func (f *fakeStatusChecker) GetRunStatus(_ context.Context, _, _ string) (string, error) {
	f.calls++
	return f.status, f.err
}

func TestSubscriber_PGFallbackEmitsEndOnTerminalStatus(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)

	checker := &fakeStatusChecker{status: "success"}
	sub, err := streambridge.NewRedisSubscriber(rdb, streambridge.SubscriberConfig{
		ReconnectMaxAttempts: 3, ReconnectBaseDelay: 10 * time.Millisecond,
		ReconnectMaxDelay: 40 * time.Millisecond, PGFallbackInterval: 50 * time.Millisecond,
	}, checker, nil)
	require.NoError(t, err)
	// Force the PG-fallback path: pretend Redis is down so the 60s-no-event
	// probe reaches the status checker (spec: only probe PG when Redis down).
	sub.WithHealthCheck(func(context.Context) bool { return false })

	// A run with no events and no end marker: Subscribe blocks, the PG-fallback
	// ticker fires, finds a terminal status, and emits a synthetic end event.
	ch, err := sub.Subscribe(ctx, "run-pg-fallback", "")
	require.NoError(t, err)
	events := drainAll(t, ch, 2*time.Second)
	require.Len(t, events, 1, "PG fallback should emit exactly one synthetic end event")
	require.Equal(t, "end", events[0].EventType)
	require.Greater(t, checker.calls, int32(0), "PG status should have been probed")
}

func TestSubscriber_PGFallbackSkippedWhenRedisHealthy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rdb := newRedisClient(t)

	checker := &fakeStatusChecker{status: "success"}
	sub, err := streambridge.NewRedisSubscriber(rdb, streambridge.SubscriberConfig{
		ReconnectMaxAttempts: 3, ReconnectBaseDelay: 10 * time.Millisecond,
		ReconnectMaxDelay: 40 * time.Millisecond, PGFallbackInterval: 50 * time.Millisecond,
	}, checker, nil)
	require.NoError(t, err)
	// Redis healthy → spec says SHALL NOT query PG.
	sub.WithHealthCheck(func(context.Context) bool { return true })

	ch, err := sub.Subscribe(ctx, "run-pg-healthy", "")
	require.NoError(t, err)
	// Let three fallback intervals pass; no event should arrive and PG must
	// not be probed.
	time.Sleep(180 * time.Millisecond)
	require.Equal(t, int32(0), checker.calls, "PG must not be probed when Redis is healthy")

	// Cancel to exit the goroutine cleanly.
	cancel()
	_, ok := <-ch
	require.False(t, ok, "channel should close on ctx cancel")
}
