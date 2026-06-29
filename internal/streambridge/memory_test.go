package streambridge

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryBackend_PublishSubscribeRoundtrip(t *testing.T) {
	mb := NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	ctx := context.Background()
	ch, err := mb.Subscribe(ctx, "run-mem-1", "")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	if err := mb.Publish(ctx, "run-mem-1", "token", []byte("hi")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := mb.PublishEnd(ctx, "run-mem-1", []byte(`{}`)); err != nil {
		t.Fatalf("PublishEnd: %v", err)
	}

	var events []StreamEvent
	deadline := time.After(time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				goto done
			}
			events = append(events, ev)
		case <-deadline:
			t.Fatalf("timed out; got %d events", len(events))
		}
	}
done:
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2 (token + end)", len(events))
	}
	if events[0].EventType != "token" {
		t.Fatalf("first event type = %q, want token", events[0].EventType)
	}
	if events[1].EventType != EventTypeEnd {
		t.Fatalf("second event type = %q, want end", events[1].EventType)
	}
}

func TestMemoryBackend_MultipleSubscribersAllReceive(t *testing.T) {
	mb := NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	ctx := context.Background()
	ch1, _ := mb.Subscribe(ctx, "run-mem-2", "")
	ch2, _ := mb.Subscribe(ctx, "run-mem-2", "")

	if err := mb.Publish(ctx, "run-mem-2", "token", []byte("x")); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := mb.PublishEnd(ctx, "run-mem-2", []byte(`{}`)); err != nil {
		t.Fatalf("PublishEnd: %v", err)
	}

	for i, ch := range []<-chan StreamEvent{ch1, ch2} {
		var got []StreamEvent
		deadline := time.After(time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					goto next
				}
				got = append(got, ev)
			case <-deadline:
				t.Fatalf("subscriber %d timed out", i)
			}
		}
	next:
		if len(got) != 2 {
			t.Fatalf("subscriber %d got %d events, want 2", i, len(got))
		}
	}
}

func TestMemoryBackend_PublishCancelDeliversOnce(t *testing.T) {
	mb := NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	ctx := context.Background()
	cancelCh, err := mb.SubscribeCancel(ctx, "run-mem-cancel")
	if err != nil {
		t.Fatalf("SubscribeCancel: %v", err)
	}
	if err := mb.PublishCancel(ctx, "run-mem-cancel"); err != nil {
		t.Fatalf("PublishCancel: %v", err)
	}
	select {
	case _, ok := <-cancelCh:
		if !ok {
			t.Fatal("cancel channel closed without firing")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel signal not delivered")
	}
	_, ok := <-cancelCh
	if ok {
		t.Fatal("cancel channel should close after firing once")
	}
}

func TestMemoryBackend_LastEventIDResume(t *testing.T) {
	mb := NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	ctx := context.Background()
	// Publish 3 events + end first (no subscriber yet — memory backend buffers).
	if err := mb.Publish(ctx, "run-mem-3", "token", []byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := mb.Publish(ctx, "run-mem-3", "token", []byte("b")); err != nil {
		t.Fatal(err)
	}
	if err := mb.Publish(ctx, "run-mem-3", "token", []byte("c")); err != nil {
		t.Fatal(err)
	}
	if err := mb.PublishEnd(ctx, "run-mem-3", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}

	// Subscribe from the 2nd entry; should get entries 3 + end.
	ch, err := mb.Subscribe(ctx, "run-mem-3", "1") // synthetic ids: 0,1,2,3
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	var got []StreamEvent
	deadline := time.After(time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				goto done
			}
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("timed out, got %d", len(got))
		}
	}
done:
	if len(got) != 2 {
		t.Fatalf("resume got %d events, want 2 (3rd token + end)", len(got))
	}
}

// TestMemoryBackend_EventLogExpired covers the 410 path: a non-empty
// lastEventID against a run that was never published is a reconnect to a log
// that no longer exists. An empty lastEventID must NOT trigger it (it starts
// fresh and waits).
func TestMemoryBackend_EventLogExpired(t *testing.T) {
	mb := NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	ctx := context.Background()

	// Never-published run + non-empty lastEventID → expired.
	if _, err := mb.Subscribe(ctx, "run-ghost", "0-5"); !errors.Is(err, ErrEventLogExpired) {
		t.Fatalf("Subscribe ghost run = %v, want ErrEventLogExpired", err)
	}

	// Empty lastEventID against the same ghost run is allowed (fresh subscribe,
	// blocks until events arrive). Drain the watcher by cancelling ctx.
	subCtx, cancel := context.WithCancel(ctx)
	ch, err := mb.Subscribe(subCtx, "run-ghost", "")
	if err != nil {
		t.Fatalf("Subscribe empty lastEventID = %v, want nil", err)
	}
	cancel()
	<-ch // watcher closes the channel on ctx cancel

	// A published run + non-empty lastEventID is fine (resume).
	if err := mb.Publish(ctx, "run-live", EventTypeToken, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := mb.Subscribe(ctx, "run-live", "0"); err != nil {
		t.Fatalf("Subscribe live run resume = %v, want nil", err)
	}
}
