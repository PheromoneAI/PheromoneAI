package streambridge

import (
	"testing"
	"time"
)

func TestSubscriber_BackoffSequence(t *testing.T) {
	sub, err := NewRedisSubscriber(nil, SubscriberConfig{
		ReconnectMaxAttempts: 10,
		ReconnectBaseDelay:   500 * time.Millisecond,
		ReconnectMaxDelay:    8 * time.Second,
	}, nil, nil)
	if err != nil {
		t.Fatalf("NewRedisSubscriber: %v", err)
	}
	// Spec: 500ms, 1s, 2s, 4s, 8s (capped), 8s, ... — base * 2^n capped at max.
	want := []time.Duration{
		500 * time.Millisecond,
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		8 * time.Second, // capped
	}
	for i, w := range want {
		if got := sub.backoff(i); got != w {
			t.Errorf("backoff(%d) = %v, want %v", i, got, w)
		}
	}
}

func TestIsTerminalStatus(t *testing.T) {
	for _, s := range []string{"success", "failed", "cancelled", "timeout"} {
		if !isTerminalStatus(s) {
			t.Errorf("isTerminalStatus(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"running", "pending", "interrupted", ""} {
		if isTerminalStatus(s) {
			t.Errorf("isTerminalStatus(%q) = true, want false", s)
		}
	}
}
