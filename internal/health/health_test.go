package health

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakePinger is a controllable Pinger for unit tests.
type fakePinger struct {
	err    error
	delay  time.Duration
	called bool
}

func (f *fakePinger) Ping(ctx context.Context) error {
	f.called = true
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.err
}

// Scenario: PG + Redis 均 ok → ready=true，body 全 ok。
func TestCheck_AllHealthy(t *testing.T) {
	res, ok := Check(context.Background(), Deps{
		PG:    &fakePinger{},
		Redis: &fakePinger{},
	})
	if !ok {
		t.Errorf("ok = false, want true")
	}
	if res.Status != Ready {
		t.Errorf("status = %q, want ready", res.Status)
	}
	if res.Postgres != "ok" {
		t.Errorf("postgres = %q, want ok", res.Postgres)
	}
	if res.Redis != "ok" {
		t.Errorf("redis = %q, want ok", res.Redis)
	}
}

// Scenario: PG ping 失败 → ready=false，postgres 含 error，redis 仍 ok。
func TestCheck_PGFailure(t *testing.T) {
	res, ok := Check(context.Background(), Deps{
		PG:    &fakePinger{err: errors.New("connection refused")},
		Redis: &fakePinger{},
	})
	if ok {
		t.Errorf("ok = true, want false")
	}
	if res.Status != NotReady {
		t.Errorf("status = %q, want not_ready", res.Status)
	}
	if res.Postgres != "error: connection refused" {
		t.Errorf("postgres = %q, want error: connection refused", res.Postgres)
	}
	if res.Redis != "ok" {
		t.Errorf("redis = %q, want ok", res.Redis)
	}
}

// Scenario: Redis ping 失败 → ready=false。
func TestCheck_RedisFailure(t *testing.T) {
	res, ok := Check(context.Background(), Deps{
		PG:    &fakePinger{},
		Redis: &fakePinger{err: errors.New("dial tcp: timeout")},
	})
	if ok {
		t.Errorf("ok = true, want false")
	}
	if res.Redis != "error: dial tcp: timeout" {
		t.Errorf("redis = %q", res.Redis)
	}
}

// Scenario: nil dep → 标记 skipped，不算失败。
func TestCheck_NilDepsSkipped(t *testing.T) {
	res, ok := Check(context.Background(), Deps{PG: &fakePinger{}})
	if !ok {
		t.Errorf("ok = false, want true (nil redis skipped)")
	}
	if res.Redis != "skipped" {
		t.Errorf("redis = %q, want skipped", res.Redis)
	}
}

// Scenario: 依赖超 3s → ctx 取消，ready=false，3s 内返回。
func TestCheck_TimeoutBounded(t *testing.T) {
	start := time.Now()
	res, ok := Check(context.Background(), Deps{
		PG:    &fakePinger{delay: 10 * time.Second},
		Redis: &fakePinger{},
	})
	elapsed := time.Since(start)
	if ok {
		t.Errorf("ok = true, want false (pg timed out)")
	}
	if elapsed >= 5*time.Second {
		t.Errorf("check took %v, want bounded under ~3s", elapsed)
	}
	if res.Status != NotReady {
		t.Errorf("status = %q, want not_ready", res.Status)
	}
}
