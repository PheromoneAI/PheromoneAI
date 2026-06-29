package streambridge

import (
	"context"
	"testing"
)

func TestMemoryBackend_PublishStatus_DeliversToWaiter(t *testing.T) {
	b := NewMemoryBackend()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, err := b.SubscribeStatus(ctx, "run-1")
	if err != nil {
		t.Fatalf("SubscribeStatus: %v", err)
	}
	// PublishStatus fires the waiter with the terminal status.
	if err := b.PublishStatus(ctx, "run-1", "success"); err != nil {
		t.Fatalf("PublishStatus: %v", err)
	}
	select {
	case s := <-ch:
		if s != "success" {
			t.Errorf("got status %q, want success", s)
		}
	default:
		t.Fatal("waiter not fired")
	}
}

func TestMemoryBackend_PublishStatus_AlreadyTerminal(t *testing.T) {
	// A waiter that subscribes AFTER the run already finished receives the
	// terminal status immediately (the poll-before-subscribe guard, in-process).
	b := NewMemoryBackend()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := b.PublishStatus(ctx, "run-1", "failed"); err != nil {
		t.Fatalf("PublishStatus: %v", err)
	}
	ch, err := b.SubscribeStatus(ctx, "run-1")
	if err != nil {
		t.Fatalf("SubscribeStatus: %v", err)
	}
	select {
	case s := <-ch:
		if s != "failed" {
			t.Errorf("got status %q, want failed", s)
		}
	default:
		t.Fatal("waiter not fired with prior status")
	}
}
