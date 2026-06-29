package worker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeStore is an in-memory WorkerStore for pool/heartbeat tests.
type fakeStore struct {
	mu       sync.Mutex
	tasks    []Run            // pending queue (FIFO)
	claimed  map[string]bool  // runIDs already claimed
	hbCalls  int              // BatchHeartbeat invocations
	hbErr    error            // inject a heartbeat error
	cancelOf map[string]int64 // CancelRunningRun invocations per runID
	updates  []UpdateRunStatusParams
	events   map[string][]RunEventRecord
	// finalStates records MarkRunFinalState calls (runID → {status, errMsg}).
	finalStates map[string]finalStateCall
}

// finalStateCall captures one MarkRunFinalState invocation.
type finalStateCall struct {
	status string
	errMsg *string
}

func newFakeStore(tasks ...Run) *fakeStore {
	return &fakeStore{tasks: tasks, claimed: map[string]bool{}, cancelOf: map[string]int64{}, events: map[string][]RunEventRecord{}, finalStates: map[string]finalStateCall{}}
}

func (s *fakeStore) FetchAndLock(_ context.Context, _ string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tasks {
		if s.claimed[t.RunID] {
			continue
		}
		s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
		s.claimed[t.RunID] = true
		return t, nil
	}
	return Run{}, ErrNoTask
}
func (s *fakeStore) UpdateRunStatus(_ context.Context, p UpdateRunStatusParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, p)
	return 1, nil
}
func (s *fakeStore) BatchHeartbeat(context.Context, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hbCalls++
	return s.hbErr
}
func (s *fakeStore) CancelRunningRun(_ context.Context, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelOf[runID]++
	return nil
}
func (s *fakeStore) ListInterruptedRunsByWorker(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}
func (s *fakeStore) MarkRunFinalState(_ context.Context, runID string, status string, errMsg *string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finalStates[runID] = finalStateCall{status: status, errMsg: errMsg}
	return 1, nil
}
func (s *fakeStore) BatchInsertRunEvents(_ context.Context, runID, _ string, events []RunEventRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events[runID] = append(s.events[runID], events...)
	return nil
}

// recordingRunner counts Execute calls and records runIDs.
type recordingRunner struct {
	mu    sync.Mutex
	runs  []string
	gate  chan struct{} // if non-nil, Execute blocks until closed
	execN atomic.Int64
}

func (r *recordingRunner) Execute(ctx context.Context, run Run) error {
	r.execN.Add(1)
	r.mu.Lock()
	r.runs = append(r.runs, run.RunID)
	gate := r.gate // read under lock; r.gate is written by the test goroutine
	r.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	return nil
}

// Scenario: 池消费所有任务后变 idle；concurrency 限制在途数。
func TestPool_DrainsTasks(t *testing.T) {
	tasks := []Run{{RunID: "r1"}, {RunID: "r2"}, {RunID: "r3"}}
	store := newFakeStore(tasks...)
	runner := &recordingRunner{}
	pool := NewPool(PoolConfig{Concurrency: 2, FetchIdleSleep: time.Millisecond}, "w1", store, runner)
	pool.sleep = func(time.Duration) {} // no real sleep: spin fast on idle

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = pool.Run(ctx) }()

	// Wait for all three runs to execute.
	waitFor(t, func() bool { return runner.execN.Load() >= 3 }, time.Second)
	cancel()
	_ = pool.Run(ctx) //nolint:errcheck // drives drain path; ctx already cancelled

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.runs) != 3 {
		t.Fatalf("executed %d runs, want 3: %v", len(runner.runs), runner.runs)
	}
}

// Scenario: concurrency=1 串行——同一时刻最多 1 个 Execute 在途。
func TestPool_ConcurrencyOneSerializes(t *testing.T) {
	tasks := []Run{{RunID: "r1"}, {RunID: "r2"}}
	store := newFakeStore(tasks...)
	runner := &recordingRunner{gate: make(chan struct{})}
	pool := NewPool(PoolConfig{Concurrency: 1, FetchIdleSleep: time.Millisecond}, "w1", store, runner)
	pool.sleep = func(time.Duration) {}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = pool.Run(ctx) }()

	// Exactly one Execute is in-flight (blocked on gate); the second task is
	// queued behind the semaphore.
	waitFor(t, func() bool { return runner.execN.Load() == 1 }, time.Second)
	if runner.execN.Load() != 1 {
		t.Fatalf("in-flight = %d, want 1", runner.execN.Load())
	}
	// Release the first; the second then runs. The gate is a closed channel,
	// so the second task's Execute reads it (under lock) and returns immediately.
	close(runner.gate)
	waitFor(t, func() bool { return runner.execN.Load() == 2 }, time.Second)
	cancel()
}

// Scenario: ctx 取消 → 主循环退出，drain 等待在途 goroutine（有 ShutdownTimeout 上限）。
func TestPool_CtxCancelExits(t *testing.T) {
	store := newFakeStore() // no tasks
	runner := &recordingRunner{}
	pool := NewPool(PoolConfig{Concurrency: 1, FetchIdleSleep: time.Millisecond, ShutdownTimeout: time.Second}, "w1", store, runner)
	pool.sleep = func(time.Duration) {}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = pool.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pool did not exit after ctx cancel")
	}
}

// Scenario: FetchAndLock 非 ErrNoTask 错误 → WARN + 重试，不退出主循环。
func TestPool_FetchErrorRetries(t *testing.T) {
	store := &errStore{}
	runner := &recordingRunner{}
	pool := NewPool(PoolConfig{Concurrency: 1, FetchIdleSleep: time.Millisecond, ShutdownTimeout: time.Second}, "w1", store, runner)
	slept := atomic.Int64{}
	pool.sleep = func(d time.Duration) { slept.Add(1) }

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = pool.Run(ctx) }()
	waitFor(t, func() bool { return slept.Load() >= 3 }, time.Second)
	cancel()
}

type errStore struct{ fakeStore }

func (s *errStore) FetchAndLock(context.Context, string) (Run, error) {
	return Run{}, errors.New("db down")
}

// waitFor polls cond until true or timeout.
func waitFor(t *testing.T, cond func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}
