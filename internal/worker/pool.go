package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// TaskRunner executes one claimed run: build the eino agent, stream events,
// write the terminal state. The pool calls Execute in a goroutine; Execute owns
// the run's full lifecycle (including cancel subscription and run_events flush).
// (Named TaskRunner to avoid colliding with the Runner struct in runner.go.)
type TaskRunner interface {
	Execute(ctx context.Context, run Run) error
}

// PoolConfig tunes the worker pool. Concurrency caps in-flight runs via a
// buffered-channel semaphore; FetchIdleSleep is the backoff between idle polls
// (no pending task); ShutdownTimeout bounds the graceful drain on ctx cancel.
type PoolConfig struct {
	Concurrency     int
	FetchIdleSleep  time.Duration
	ShutdownTimeout time.Duration
}

// Pool polls the runs table for pending tasks and hands each to a Runner. A
// buffered channel of size Concurrency caps in-flight runs (a semaphore): the
// main loop blocks on sem<- until a slot frees, then FetchAndLocks. ErrNoTask
// releases the slot and sleeps FetchIdleSleep. On ctx cancel the loop returns
// and Run waits for in-flight goroutines (bounded by ShutdownTimeout).
type Pool struct {
	cfg      PoolConfig
	workerID string
	store    WorkerStore
	runner   TaskRunner
	sem      chan struct{}
	wg       sync.WaitGroup
	logger   *slog.Logger
	now      func() time.Time
	sleep    func(time.Duration)
}

// NewPool builds a Pool. The semaphore is make(chan struct{}, Concurrency). A
// non-positive Concurrency defaults to 1 so a misconfigured worker still makes
// progress.
func NewPool(cfg PoolConfig, workerID string, store WorkerStore, runner TaskRunner) *Pool {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.FetchIdleSleep <= 0 {
		cfg.FetchIdleSleep = 200 * time.Millisecond
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = 30 * time.Second
	}
	return &Pool{
		cfg:      cfg,
		workerID: workerID,
		store:    store,
		runner:   runner,
		sem:      make(chan struct{}, cfg.Concurrency),
		logger:   slog.Default(),
		now:      time.Now,
		sleep:    time.Sleep,
	}
}

// Run is the pool main loop. It returns when ctx is cancelled, after waiting
// (up to ShutdownTimeout) for in-flight runs to finish. A FetchAndLock DB error
// (other than ErrNoTask) is logged and retried after FetchIdleSleep — a
// transient DB blip must not kill the worker.
func (p *Pool) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			p.drain()
			return ctx.Err()
		default:
		}

		select {
		case <-ctx.Done():
			p.drain()
			return ctx.Err()
		case p.sem <- struct{}{}:
		}

		task, err := p.store.FetchAndLock(ctx, p.workerID)
		if err != nil {
			// Release the slot we just took; we have no task for it.
			<-p.sem
			if errors.Is(err, ErrNoTask) {
				p.sleep(p.cfg.FetchIdleSleep)
				continue
			}
			p.logger.Warn("fetch_and_lock_failed", "error", err)
			p.sleep(p.cfg.FetchIdleSleep)
			continue
		}

		p.wg.Add(1)
		go func(t Run) {
			defer func() {
				<-p.sem
				p.wg.Done()
			}()
			if err := p.runner.Execute(ctx, t); err != nil {
				p.logger.Warn("runner_execute_failed", "run_id", t.RunID, "error", err)
			}
		}(task)
	}
}

// drain waits for in-flight runs to finish, bounded by ShutdownTimeout. A
// timeout logs and returns — the runs keep running detached (the heartbeat
// reaper cronjob will reset them), and the process exits so K8s can restart.
func (p *Pool) drain() {
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(p.cfg.ShutdownTimeout):
		p.logger.Warn("shutdown_timeout_forcing_exit", "timeout", p.cfg.ShutdownTimeout)
	}
}

// InFlight returns the number of currently-running goroutines (sem fill level).
// Used by the /metrics gauge; safe to call concurrently with Run.
func (p *Pool) InFlight() int {
	return len(p.sem)
}
