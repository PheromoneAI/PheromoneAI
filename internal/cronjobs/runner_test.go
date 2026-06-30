package cronjobs

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// newTestRunner builds a Runner with a fakeLocker (always acquires) + fakeStore,
// ready for dispatch tests.
func newTestRunner(t *testing.T, locker Locker) (*Runner, *fakeStore, *prometheus.Registry) {
	t.Helper()
	if locker == nil {
		locker = newFakeLocker()
	}
	reg := prometheus.NewRegistry()
	metrics := NewMetrics(reg)
	r := newRunner(locker, cfg(), metrics)
	store := &fakeStore{}
	r.SetStore(store)
	return r, store, reg
}

// Scenario: Run 已知任务 → 拿锁成功 → 执行 → success metric。
func TestRunner_RunSuccess(t *testing.T) {
	r, store, reg := newTestRunner(t, nil)
	store.resetStaleResult = []string{"run-1"}

	if err := r.Run(context.Background(), "worker_heartbeat_timeout"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterLabelValue(t, reg, "cronjob_runs_total", "status", "success"); got != 1 {
		t.Errorf("success metric = %v, want 1", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_runs_total", "task", "worker_heartbeat_timeout"); got != 1 {
		t.Errorf("task metric = %v, want 1", got)
	}
}

// Scenario: Run 未知任务 → error。
func TestRunner_RunUnknownTask(t *testing.T) {
	r, _, _ := newTestRunner(t, nil)

	err := r.Run(context.Background(), "bogus")
	if err == nil {
		t.Fatal("expected error for unknown task")
	}
}

// Scenario: 锁被持有 → skipped metric，无 error。
func TestRunner_RunSkippedWhenLockHeld(t *testing.T) {
	locker := newFakeLocker()
	locker.held[LockAgentPurge] = true // 模拟其他副本持有
	r, _, reg := newTestRunner(t, locker)

	if err := r.Run(context.Background(), "agent_purge"); err != nil {
		t.Fatalf("skipped should not be an error, got %v", err)
	}
	if got := counterLabelValue(t, reg, "cronjob_runs_total", "status", "skipped"); got != 1 {
		t.Errorf("skipped metric = %v, want 1", got)
	}
}

// Scenario: 任务返回 error → error metric + error 透传。
func TestRunner_RunError(t *testing.T) {
	r, store, reg := newTestRunner(t, nil)
	store.purgeableAgentsResult = []string{"agent-1"}
	store.purgeAgentErr = errors.New("purge failed")

	err := r.Run(context.Background(), "agent_purge")
	if err == nil {
		t.Fatal("expected task error to propagate")
	}
	if got := counterLabelValue(t, reg, "cronjob_runs_total", "status", "error"); got != 1 {
		t.Errorf("error metric = %v, want 1", got)
	}
}

// Scenario: RunAll 跑全部 7 任务（锁都拿到）→ 无 error。
func TestRunner_RunAll(t *testing.T) {
	r, _, reg := newTestRunner(t, nil)

	if err := r.RunAll(context.Background()); err != nil {
		t.Fatalf("RunAll unexpected error: %v", err)
	}
	// 7 个任务各 success 一次（fakeStore 默认空结果，任务无 error）。
	// counterValue sums across all label pairs (7 distinct task labels × 1).
	if got := counterValue(t, reg, "cronjob_runs_total"); got != 7 {
		t.Errorf("cronjob_runs_total sum = %v, want 7", got)
	}
}

// Scenario: RunAll 遇任务 error → 返回 error，后续任务不跑。
func TestRunner_RunAllStopsOnError(t *testing.T) {
	r, store, _ := newTestRunner(t, nil)
	// worker_heartbeat_timeout 是第一个任务；让它失败。
	store.resetStaleErr = errors.New("db down")

	err := r.RunAll(context.Background())
	if err == nil {
		t.Fatal("expected RunAll to surface first task error")
	}
}

// Scenario: TaskNames 返回 7 个任务名。
func TestRunner_TaskNames(t *testing.T) {
	r, _, _ := newTestRunner(t, nil)
	names := r.TaskNames()
	if len(names) != 7 {
		t.Fatalf("expected 7 task names, got %d: %v", len(names), names)
	}
}
