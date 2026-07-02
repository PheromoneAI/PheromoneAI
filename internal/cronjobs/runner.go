package cronjobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// Runner dispatches a named task under its advisory lock and records metrics.
// A single Runner instance is built in cmd/cronjobs/main; Run is called once
// (for -task) or per task (for -all). The advisory lock guarantees at-most-one
// replica executes a given task at a time.
type Runner struct {
	locker  Locker
	store   Store
	cfg     config.CronjobsConfig
	metrics *Metrics
	tasks   map[string]Task
}

// NewRunner builds a Runner over the pool with a production pgLocker. The task
// registry is fixed (the 7 maintenance tasks); Run/RunAll dispatch by name.
func NewRunner(pool *pgxpool.Pool, cfg config.CronjobsConfig, metrics *Metrics) *Runner {
	return newRunner(&pgLocker{pool: pool}, cfg, metrics)
}

// newRunner is the testable constructor: it accepts a Locker so unit tests can
// inject a fakeLocker without a live database. The Store is wired later via
// SetStore (the cronjobs main builds the store after the runner; tests inject a
// fakeStore directly).
func newRunner(locker Locker, cfg config.CronjobsConfig, metrics *Metrics) *Runner {
	r := &Runner{
		locker:  locker,
		cfg:     cfg,
		metrics: metrics,
		tasks:   map[string]Task{},
	}
	for _, t := range r.allTasks() {
		r.tasks[t.Name] = t
	}
	return r
}

// SetStore wires the Store (the task functions close over r.store). Called by
// main after building the pg store; tests call it with a fakeStore.
func (r *Runner) SetStore(store Store) { r.store = store }

// allTasks returns the 7 maintenance tasks with their fixed lock IDs and task
// functions. The functions close over the Runner's store/cfg/metrics via the
// Run method's receiver, so they are wired here as method values.
func (r *Runner) allTasks() []Task {
	return []Task{
		{Name: "worker_heartbeat_timeout", LockID: LockWorkerHeartbeat, Run: heartbeatTask},
		{Name: "agent_purge", LockID: LockAgentPurge, Run: agentPurgeTask},
		{Name: "team_purge", LockID: LockTeamPurge, Run: teamPurgeTask},
		{Name: "memory_retention", LockID: LockMemoryRetention, Run: memoryRetentionTask},
		{Name: "memory_vector_dedup", LockID: LockMemoryDedup, Run: memoryVectorDedupTask},
		{Name: "eval_share_cleanup", LockID: LockShareCleanup, Run: evalShareCleanupTask},
		{Name: "a2a_session_gc", LockID: LockA2ASessionGC, Run: a2aSessionGCTask},
	}
}

// TaskNames returns the registered task names (for -all iteration order + help).
func (r *Runner) TaskNames() []string {
	tasks := r.allTasks()
	out := make([]string, len(tasks))
	for i, t := range tasks {
		out[i] = t.Name
	}
	return out
}

// Run executes one named task under its advisory lock. Returns nil if the lock
// was not acquired (another replica is running it; "skipped" metric recorded)
// or if the task succeeded; returns the task error otherwise (caller exits 1).
func (r *Runner) Run(ctx context.Context, name string) error {
	task, ok := r.tasks[name]
	if !ok {
		return fmt.Errorf("unknown task %q (available: %v)", name, r.TaskNames())
	}
	return r.runTask(ctx, task)
}

// RunAll executes every registered task in order, each under its own advisory
// lock. Returns the first error encountered (subsequent tasks are skipped so a
// failure is visible rather than masked). A skipped lock (another replica
// holds it) is NOT an error — RunAll continues to the next task.
func (r *Runner) RunAll(ctx context.Context) error {
	for _, task := range r.allTasks() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.runTask(ctx, task); err != nil {
			return fmt.Errorf("task %s: %w", task.Name, err)
		}
	}
	return nil
}

// runTask is the shared dispatch: acquire the advisory lock, run the task body,
// record success/error/skipped + duration metrics.
func (r *Runner) runTask(ctx context.Context, task Task) error {
	start := time.Now()
	ran, err := withAdvisoryLock(ctx, r.locker, task.LockID, func(ctx context.Context) error {
		return task.Run(ctx, r.store, r.cfg, r.metrics)
	})
	elapsed := time.Since(start).Seconds()
	if !ran {
		r.metrics.TaskSkipped(task.Name)
		slog.Info("cronjob skipped (lock held by another instance)", "task", task.Name)
		return nil
	}
	if err != nil {
		r.metrics.TaskRun(task.Name, "error", elapsed)
		return err
	}
	r.metrics.TaskRun(task.Name, "success", elapsed)
	return nil
}
