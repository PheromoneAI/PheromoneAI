package cronjobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeLocker records TryLock/Unlock calls and is programmable per lockID.
type fakeLocker struct {
	mu       sync.Mutex
	held     map[int64]bool // lockIDs currently held by someone
	calls    []int64        // TryLock call sequence
	unlocks  []int64        // Unlock call sequence
	tryFail  map[int64]bool // lockIDs forced to fail TryLock
	unlockOK map[int64]bool // whether Unlock returns true (default true)
}

func newFakeLocker() *fakeLocker {
	return &fakeLocker{
		held:     map[int64]bool{},
		tryFail:  map[int64]bool{},
		unlockOK: map[int64]bool{},
	}
}

func (f *fakeLocker) TryLock(ctx context.Context, lockID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, lockID)
	if f.tryFail[lockID] {
		return false, errors.New("forced lock error")
	}
	if f.held[lockID] {
		return false, nil
	}
	f.held[lockID] = true
	return true, nil
}

func (f *fakeLocker) Unlock(ctx context.Context, lockID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unlocks = append(f.unlocks, lockID)
	delete(f.held, lockID)
	if ok, set := f.unlockOK[lockID]; set && !ok {
		return false, nil
	}
	return true, nil
}

// Scenario: 拿锁成功 → fn 执行，返回 (ran=true, fn 的 error)，且 unlock 被调用。
func TestWithAdvisoryLock_AcquiredRunsFn(t *testing.T) {
	locker := newFakeLocker()
	called := false

	ran, err := withAdvisoryLock(context.Background(), locker, LockWorkerHeartbeat, func(context.Context) error {
		called = true
		return nil
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ran {
		t.Fatal("expected ran=true when lock acquired")
	}
	if !called {
		t.Fatal("fn should have been called when lock acquired")
	}
	if len(locker.unlocks) != 1 || locker.unlocks[0] != LockWorkerHeartbeat {
		t.Fatalf("unlock should be called once for lock %d, got %v", LockWorkerHeartbeat, locker.unlocks)
	}
}

// Scenario: 拿锁失败（其他副本持有）→ fn 不执行，返回 (ran=false, nil)，不调 unlock。
func TestWithAdvisoryLock_BusySkipsFn(t *testing.T) {
	locker := newFakeLocker()
	// 预占锁模拟其他副本持有。
	locker.held[LockAgentPurge] = true
	called := false

	ran, err := withAdvisoryLock(context.Background(), locker, LockAgentPurge, func(context.Context) error {
		called = true
		return nil
	})

	if err != nil {
		t.Fatalf("unexpected error when lock busy: %v", err)
	}
	if ran {
		t.Fatal("expected ran=false when lock busy")
	}
	if called {
		t.Fatal("fn should NOT be called when lock busy")
	}
	if len(locker.unlocks) != 0 {
		t.Fatalf("unlock should NOT be called when lock busy, got %v", locker.unlocks)
	}
}

// Scenario: fn 返回 error → 透传 error，但仍 ran=true，unlock 仍被调用（defer）。
func TestWithAdvisoryLock_FnErrorPropagated(t *testing.T) {
	locker := newFakeLocker()
	fnErr := errors.New("boom")

	ran, err := withAdvisoryLock(context.Background(), locker, LockTeamPurge, func(context.Context) error {
		return fnErr
	})

	if !errors.Is(err, fnErr) {
		t.Fatalf("expected fn error to propagate, got %v", err)
	}
	if !ran {
		t.Fatal("expected ran=true even when fn errors (lock was acquired)")
	}
	if len(locker.unlocks) != 1 {
		t.Fatalf("unlock should still be called on fn error (defer), got %v", locker.unlocks)
	}
}

// Scenario: TryLock 返回 error → 透传 error，ran=false。
func TestWithAdvisoryLock_LockErrorPropagated(t *testing.T) {
	locker := newFakeLocker()
	locker.tryFail[LockMemoryRetention] = true

	ran, err := withAdvisoryLock(context.Background(), locker, LockMemoryRetention, func(context.Context) error {
		t.Fatal("fn should not be called when TryLock errors")
		return nil
	})

	if err == nil {
		t.Fatal("expected TryLock error to propagate")
	}
	if ran {
		t.Fatal("expected ran=false when TryLock errors")
	}
}

// Scenario: 并发两 goroutine 同 lockID → 恰一 ran=true 一 ran=false（互斥）。
// fn 阻塞在 barrier 上，保证第一个拿锁的 goroutine 持锁期间第二个 TryLock
// 真正并发竞争（否则顺序执行会让第二个在第一个 Unlock 后也拿到锁）。
func TestWithAdvisoryLock_ConcurrentMutualExclusion(t *testing.T) {
	locker := newFakeLocker()
	barrier := make(chan struct{})
	started := make(chan struct{})
	var ranTrue, ranFalse int64
	var wg sync.WaitGroup
	var mu sync.Mutex

	run := func() {
		defer wg.Done()
		ran, _ := withAdvisoryLock(context.Background(), locker, LockA2ASessionGC, func(context.Context) error {
			// 信号：已拿到锁并进入 fn，让另一个 goroutine 开始 TryLock。
			select {
			case started <- struct{}{}:
			default:
			}
			// 阻塞直到测试允许 fn 返回（此时另一个 TryLock 已被拒绝）。
			<-barrier
			return nil
		})
		mu.Lock()
		if ran {
			ranTrue++
		} else {
			ranFalse++
		}
		mu.Unlock()
	}

	wg.Add(2)
	go run()
	// 等第一个 goroutine 拿到锁并进入 fn。
	<-started
	go run() // 第二个此时 TryLock 必失败（锁被第一个持有）
	// 给第二个 TryLock 一点时间被拒绝。
	time.Sleep(50 * time.Millisecond)
	close(barrier)
	wg.Wait()

	if ranTrue != 1 || ranFalse != 1 {
		t.Fatalf("expected exactly 1 ran=true and 1 ran=false, got true=%d false=%d", ranTrue, ranFalse)
	}
}
