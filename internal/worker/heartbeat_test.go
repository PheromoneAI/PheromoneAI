package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// hbStore counts BatchHeartbeat calls and can inject an error.
type hbStore struct {
	calls atomic.Int64
	err   error
}

func (s *hbStore) BatchHeartbeat(context.Context, string) error {
	s.calls.Add(1)
	return s.err
}

// Scenario: ticker 触发 → BatchHeartbeat 被调用。
func TestHeartbeat_Ticks(t *testing.T) {
	store := &hbStore{}
	hb := NewHeartbeat(HeartbeatConfig{Interval: 5 * time.Millisecond}, "w1", store)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hb.Run(ctx) }()
	waitFor(t, func() bool { return store.calls.Load() >= 3 }, time.Second)
	cancel()

	// LastTick recorded a success.
	if hb.LastTick().IsZero() {
		t.Fatal("LastTick zero after successful ticks")
	}
}

// Scenario: BatchHeartbeat 失败 → WARN + 下次重试，不退出 goroutine。
func TestHeartbeat_RetriesOnFailure(t *testing.T) {
	store := &hbStore{err: errors.New("db blip")}
	hb := NewHeartbeat(HeartbeatConfig{Interval: 5 * time.Millisecond}, "w1", store)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hb.Run(ctx) }()
	// Despite errors, the ticker keeps firing.
	waitFor(t, func() bool { return store.calls.Load() >= 3 }, time.Second)
	cancel()

	// No success → LastTick stays zero.
	if !hb.LastTick().IsZero() {
		t.Fatal("LastTick non-zero when every heartbeat failed")
	}
}

// Scenario: ctx 取消 → goroutine 退出，返回 nil。
func TestHeartbeat_CtxCancelExits(t *testing.T) {
	store := &hbStore{}
	hb := NewHeartbeat(HeartbeatConfig{Interval: 10 * time.Millisecond}, "w1", store)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = hb.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("heartbeat did not exit after ctx cancel")
	}
}
