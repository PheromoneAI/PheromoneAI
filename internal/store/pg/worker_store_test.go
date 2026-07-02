//go:build integration

package pg_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/worker"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newWorkerDB migrates a fresh pgvector container and returns the pg.Client
// (for direct SQL) + a WorkerStore over its pool. The runs table (migration
// 0005) backs FetchAndLock/Update; run_events (0005) backs BatchInsert. The
// container auto-closes.
func newWorkerDB(t *testing.T) (*pg.Client, *pg.WorkerStore) {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, configFromConnString(t, h.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}
	t.Cleanup(c.Close)
	return c, pg.NewWorkerStore(c.Pool)
}

// insertPendingRun writes a raw pending runs row for FetchAndLock to claim.
// assistant_id has no FK, so any value works. priority=0, source=api.
func insertPendingRun(t *testing.T, c *pg.Client, runID, threadID, agentID string) {
	t.Helper()
	_, err := c.Pool.Exec(context.Background(), `
		INSERT INTO runs (run_id, thread_id, assistant_id, source, input, status)
		VALUES ($1, $2, $3, 'api', '[]'::jsonb, 'pending')`,
		runID, threadID, agentID)
	if err != nil {
		t.Fatalf("insert pending run: %v", err)
	}
}

// runStatus reads a run's status + worker_id directly.
func runStatus(t *testing.T, c *pg.Client, runID string) (status, workerID string) {
	t.Helper()
	err := c.Pool.QueryRow(context.Background(),
		`SELECT status, COALESCE(worker_id,'') FROM runs WHERE run_id=$1`, runID).Scan(&status, &workerID)
	if err != nil {
		t.Fatalf("read run %s: %v", runID, err)
	}
	return status, workerID
}

// Scenario: FetchAndLock 抢到 pending → status=running + worker_id 标记；无任务
// → ErrNoTask。
func TestWorkerStore_FetchAndLock(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "t1", "a1")

	run, err := s.FetchAndLock(context.Background(), "w-1")
	if err != nil {
		t.Fatalf("FetchAndLock: %v", err)
	}
	if run.RunID != "r1" || run.AgentID != "a1" {
		t.Fatalf("claimed run = %+v", run)
	}
	status, wid := runStatus(t, c, "r1")
	if status != "running" || wid != "w-1" {
		t.Fatalf("after lock status=%q worker=%q, want running/w-1", status, wid)
	}
	if _, err := s.FetchAndLock(context.Background(), "w-1"); !errors.Is(err, worker.ErrNoTask) {
		t.Fatalf("second FetchAndLock err = %v, want ErrNoTask", err)
	}
}

// Scenario: 同 thread 互斥——一个 thread 已有 running run 时，同 thread 的
// pending run 不被抢。
func TestWorkerStore_ThreadMutualExclusion(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "shared-thread", "a1")
	insertPendingRun(t, c, "r2", "shared-thread", "a1")

	if _, err := s.FetchAndLock(context.Background(), "w-1"); err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := s.FetchAndLock(context.Background(), "w-2"); !errors.Is(err, worker.ErrNoTask) {
		t.Fatalf("second lock err = %v, want ErrNoTask (thread busy)", err)
	}
}

// Scenario: 跨 thread 并发——不同 thread 的 pending run 可被不同 worker 各自抢到。
func TestWorkerStore_CrossThreadConcurrency(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "tA", "a1")
	insertPendingRun(t, c, "r2", "tB", "a1")

	r1, err := s.FetchAndLock(context.Background(), "w-1")
	if err != nil {
		t.Fatalf("lock r1: %v", err)
	}
	r2, err := s.FetchAndLock(context.Background(), "w-2")
	if err != nil {
		t.Fatalf("lock r2: %v", err)
	}
	if r1.RunID == r2.RunID {
		t.Fatalf("both workers grabbed %s — cross-thread concurrency broken", r1.RunID)
	}
}

// Scenario: UpdateRunStatus 写终态，WHERE status='running' 防覆盖。
func TestWorkerStore_UpdateRunStatus(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "t1", "a1")
	if _, err := s.FetchAndLock(context.Background(), "w-1"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	rows, err := s.UpdateRunStatus(context.Background(), worker.UpdateRunStatusParams{
		RunID: "r1", Status: worker.StatusSuccess, TotalTokens: 42, DurationMs: 123,
	})
	if err != nil {
		t.Fatalf("UpdateRunStatus: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
	status, _ := runStatus(t, c, "r1")
	if status != "success" {
		t.Fatalf("status = %q, want success", status)
	}
	// Second update (row already terminal) → 0 rows, no error, no clobber.
	rows, err = s.UpdateRunStatus(context.Background(), worker.UpdateRunStatusParams{
		RunID: "r1", Status: worker.StatusFailed,
	})
	if err != nil {
		t.Fatalf("second UpdateRunStatus: %v", err)
	}
	if rows != 0 {
		t.Fatalf("rows = %d, want 0 (already terminal)", rows)
	}
	status, _ = runStatus(t, c, "r1")
	if status != "success" {
		t.Fatalf("status clobbered to %q, want success", status)
	}
}

// Scenario: BatchHeartbeat 刷新该 worker 所有 running run 的心跳时间。
func TestWorkerStore_BatchHeartbeat(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "t1", "a1")
	insertPendingRun(t, c, "r2", "t2", "a1")
	if _, err := s.FetchAndLock(context.Background(), "w-1"); err != nil {
		t.Fatalf("lock r1: %v", err)
	}
	if _, err := s.FetchAndLock(context.Background(), "w-1"); err != nil {
		t.Fatalf("lock r2: %v", err)
	}
	if err := s.BatchHeartbeat(context.Background(), "w-1"); err != nil {
		t.Fatalf("BatchHeartbeat: %v", err)
	}
	var n int
	if err := c.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM runs WHERE worker_id='w-1' AND last_heartbeat_time IS NOT NULL`).Scan(&n); err != nil {
		t.Fatalf("count heartbeats: %v", err)
	}
	if n != 2 {
		t.Fatalf("heartbeat'd runs = %d, want 2", n)
	}
}

// Scenario: CancelRunningRun 把 running run 翻成 cancelled（幂等）。
func TestWorkerStore_CancelRunningRun(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "t1", "a1")
	if _, err := s.FetchAndLock(context.Background(), "w-1"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if err := s.CancelRunningRun(context.Background(), "r1"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	status, _ := runStatus(t, c, "r1")
	if status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", status)
	}
	if err := s.CancelRunningRun(context.Background(), "r1"); err != nil {
		t.Fatalf("second cancel: %v", err)
	}
}

// Scenario: BatchInsertRunEvents 批量落 run_events（单事务），(run_id, seq)
// 顺序保留。
func TestWorkerStore_BatchInsertRunEvents(t *testing.T) {
	c, s := newWorkerDB(t)
	insertPendingRun(t, c, "r1", "t1", "a1")
	events := []worker.RunEventRecord{
		{Seq: 0, EventType: "token", Payload: []byte(`{"delta":"hi"}`)},
		{Seq: 1, EventType: "tool_call", Payload: []byte(`{"name":"x"}`)},
		{Seq: 2, EventType: "end", Payload: []byte(`{}`)},
	}
	if err := s.BatchInsertRunEvents(context.Background(), "r1", "t1", events); err != nil {
		t.Fatalf("BatchInsertRunEvents: %v", err)
	}
	var n int
	if err := c.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM run_events WHERE run_id='r1'`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 3 {
		t.Fatalf("inserted %d events, want 3", n)
	}
}

// Scenario: 多 worker 并发抢不同 thread 的任务——无阻塞、无重复领取。
func TestWorkerStore_ConcurrentClaimersNoDup(t *testing.T) {
	c, s := newWorkerDB(t)
	for i := 0; i < 4; i++ {
		insertPendingRun(t, c, "r"+itoa(i), "t"+itoa(i), "a1")
	}
	var (
		mu       sync.Mutex
		claimed  []string
		workersN = 4
		wg       sync.WaitGroup
	)
	wg.Add(workersN)
	for i := 0; i < workersN; i++ {
		go func(wid string) {
			defer wg.Done()
			for {
				run, err := s.FetchAndLock(context.Background(), wid)
				if errors.Is(err, worker.ErrNoTask) {
					return
				}
				if err != nil {
					return
				}
				mu.Lock()
				claimed = append(claimed, run.RunID)
				mu.Unlock()
			}
		}("w" + itoa(i))
	}
	wg.Wait()
	time.Sleep(50 * time.Millisecond) // let racing ErrNoTask retries settle

	mu.Lock()
	defer mu.Unlock()
	seen := map[string]int{}
	for _, id := range claimed {
		seen[id]++
	}
	for id, n := range seen {
		if n > 1 {
			t.Fatalf("run %s claimed %d times — duplicate claim across workers", id, n)
		}
	}
	if len(seen) != 4 {
		t.Fatalf("claimed %d distinct runs, want 4: %v", len(seen), claimed)
	}
}

// itoa is a tiny int->string to avoid strconv import clutter.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
