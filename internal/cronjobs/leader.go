// Package cronjobs implements the pheromoneai cronjobs binary's task runner.
//
// cronjobs is a short-lived process triggered by Kubernetes CronJob with
// -task=<name> (or -all for local dev). Each of the 7 maintenance tasks runs
// under a PG Advisory Lock so that concurrent CronJob replicas (concurrencyPolicy
// misconfigured, or a slow run overlapping the next schedule) cannot both
// execute the same task: the first to call pg_try_advisory_lock wins, the rest
// exit 0 with a "skipped" metric. After running, metrics are pushed to
// Pushgateway (the process exits before Prometheus could scrape it).
package cronjobs

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Lock IDs are fixed int64 constants, one per task, per design.md. The same
// lockID across every cluster replica guarantees at-most-one execution of a
// task at any instant (PG advisory locks are cluster-wide for a given int64).
const (
	LockWorkerHeartbeat int64 = 1001
	LockAgentPurge      int64 = 1002
	LockTeamPurge       int64 = 1003
	LockMemoryRetention int64 = 1004
	LockMemoryDedup     int64 = 1005
	LockShareCleanup    int64 = 1006
	LockA2ASessionGC    int64 = 1007
)

// Locker abstracts the PG advisory-lock primitives so the leader logic is
// unit-testable without a live database. The production implementation
// (pgLocker) binds each TryLock to a dedicated pooled connection and releases
// it on Unlock, because pg_try_advisory_lock is session-scoped: the lock is
// held by the backend connection, not the transaction, so lock and unlock must
// land on the same connection.
type Locker interface {
	TryLock(ctx context.Context, lockID int64) (bool, error)
	Unlock(ctx context.Context, lockID int64) (bool, error)
}

// withAdvisoryLock runs fn under the named advisory lock. It returns
// (ran=true, fnErr) when the lock was acquired (fnErr is nil on success), and
// (ran=false, nil) when another instance held the lock (fn is not called). A
// TryLock error propagates as (false, err). Unlock is deferred after a
// successful TryLock so fn panics or errors still release the lock.
func withAdvisoryLock(ctx context.Context, locker Locker, lockID int64, fn func(context.Context) error) (bool, error) {
	acquired, err := locker.TryLock(ctx, lockID)
	if err != nil {
		return false, fmt.Errorf("acquire advisory lock %d: %w", lockID, err)
	}
	if !acquired {
		return false, nil
	}
	defer func() {
		if _, uerr := locker.Unlock(ctx, lockID); uerr != nil {
			slog.Warn("advisory unlock failed", "lock_id", lockID, "error", uerr)
		}
	}()
	if err := fn(ctx); err != nil {
		return true, err
	}
	return true, nil
}

// WithAdvisoryLock is the production entry point: it builds a pgLocker over the
// pool and delegates to withAdvisoryLock. Task code inside fn uses the pool
// directly for its own transactions; the advisory lock only needs to guarantee
// at-most-one replica runs the task, not that fn's transaction shares the
// lock-holding connection.
func WithAdvisoryLock(ctx context.Context, pool *pgxpool.Pool, lockID int64, fn func(context.Context) error) (bool, error) {
	return withAdvisoryLock(ctx, &pgLocker{pool: pool}, lockID, fn)
}

// pgLocker implements Locker against a pgxpool. Each acquired lockID is bound
// to the pooled connection that ran pg_try_advisory_lock; Unlock runs
// pg_advisory_unlock on that same connection (the backend holds the lock, not
// the transaction) and then returns the connection to the pool. The mutex
// guards the conn map; a single task's lock/unlock is sequential, but the
// runner may hold several task lockIDs across goroutines during -all.
type pgLocker struct {
	pool  *pgxpool.Pool
	mu    sync.Mutex
	conns map[int64]*pgxpool.Conn
}

// TryLock acquires a dedicated connection and runs pg_try_advisory_lock. On
// success the connection is retained for Unlock; on failure (false) or error
// the connection is released immediately.
func (l *pgLocker) TryLock(ctx context.Context, lockID int64) (bool, error) {
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire connection: %w", err)
	}
	var ok bool
	err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockID).Scan(&ok)
	if err != nil {
		conn.Release()
		return false, fmt.Errorf("pg_try_advisory_lock: %w", err)
	}
	if !ok {
		conn.Release()
		return false, nil
	}
	l.mu.Lock()
	if l.conns == nil {
		l.conns = map[int64]*pgxpool.Conn{}
	}
	l.conns[lockID] = conn
	l.mu.Unlock()
	return true, nil
}

// Unlock runs pg_advisory_unlock on the connection that acquired the lock, then
// releases it back to the pool. A missing connection (double-unlock) returns
// (false, nil) without error.
func (l *pgLocker) Unlock(ctx context.Context, lockID int64) (bool, error) {
	l.mu.Lock()
	conn, ok := l.conns[lockID]
	delete(l.conns, lockID)
	l.mu.Unlock()
	if !ok || conn == nil {
		return false, nil
	}
	defer conn.Release()
	var released bool
	err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1)", lockID).Scan(&released)
	if err != nil {
		return false, fmt.Errorf("pg_advisory_unlock: %w", err)
	}
	if !released {
		// Not fatal: the session may have already released (e.g. connection
		// recycled). Logged by the caller; the lock is gone either way.
		slog.Warn("advisory unlock returned false", "lock_id", lockID)
	}
	return released, nil
}

// Compile-time check that pgLocker satisfies Locker.
var _ Locker = (*pgLocker)(nil)

// clampInt32 narrows an int to int32 without overflowing (gosec G115). Config
// fields are validated to small ranges (batch_size <= 10000, days >= 1), so the
// clamp is a no-op in practice — it exists to document that the conversion is
// safe and silence the linter. Mirrors internal/worker.clampInt32.
func clampInt32(n int) int32 {
	if n > 2147483647 {
		return 2147483647
	}
	if n < -2147483648 {
		return -2147483648
	}
	return int32(n)
}
