package worker

import (
	"context"
	"testing"
	"time"
)

// fakeCancelSub hands back a channel the test controls.
type fakeCancelSub struct {
	ch  chan struct{}
	err error
}

func (f *fakeCancelSub) SubscribeCancel(_ context.Context, _ string) (<-chan struct{}, error) {
	return f.ch, f.err
}

// Scenario: cancel 信号到达 → 本地 ctx 被取消。
func TestCancelMonitor_SignalCancelsCtx(t *testing.T) {
	ch := make(chan struct{}, 1)
	sub := &fakeCancelSub{ch: ch}
	m := NewCancelMonitor(sub, "run-1", nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Watch(ctx, cancel); close(done) }()

	// Fire the cancel signal.
	ch <- struct{}{}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("local ctx not cancelled after cancel signal")
	}
	<-done
}

// Scenario: run 正常结束（ctx 取消）→ 不触发 cancel，Watch 退出。
func TestCancelMonitor_RunEndsNoSignal(t *testing.T) {
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	m := NewCancelMonitor(sub, "run-2", nil)

	ctx, cancel := context.WithCancel(context.Background())
	fired := make(chan struct{})
	go func() {
		m.Watch(ctx, cancel)
		close(fired)
	}()
	cancel()
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("Watch did not exit after ctx cancel")
	}
}

// Scenario: SubscribeCancel 失败（Redis 不可达）→ Watch 优雅返回，不 panic，
// 不阻塞 run。
func TestCancelMonitor_SubscribeErrorGraceful(t *testing.T) {
	sub := &fakeCancelSub{err: context.DeadlineExceeded}
	m := NewCancelMonitor(sub, "run-3", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Watch(ctx, cancel); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Watch did not return on SubscribeCancel error")
	}
}
