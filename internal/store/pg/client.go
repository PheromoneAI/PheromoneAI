// Package pg wraps a pgx/v5 connection pool with pheromoneai's pool sizing,
// startup validation (reachability + pgvector extension), and a per-connection
// statement_timeout guard. Every binary (admin/gateway/worker/cronjobs) opens
// one Client at startup and closes it on shutdown.
package pg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// ErrPgvectorMissing is returned by Open when the target database does not have
// the `vector` extension installed. The caller should引导 the operator to run
// `make migrate-up` before retrying.
var ErrPgvectorMissing = errors.New("pgvector extension not installed; run `make migrate-up` first")

// Client owns a pgx connection pool. The zero value is not usable; construct it
// with Open.
type Client struct {
	Pool *pgxpool.Pool
	cfg  config.DatabaseConfig
}

// Config is the configuration Open consumes. It is an alias of
// config.DatabaseConfig so cmd mains can pass cfg.Database directly without a
// manual conversion step.
type Config = config.DatabaseConfig

// Open builds the pool, pings it once, and verifies the pgvector extension is
// installed. Any failure returns an error that names the target host so the
// startup banner is actionable. The pool is closed on error.
func Open(ctx context.Context, cfg Config) (*Client, error) {
	poolCfg, err := buildPoolConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("parse pg config for %s@%s:%d/%s: %w", cfg.User, cfg.Host, cfg.Port, cfg.Name, err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create pg pool for %s@%s:%d/%s: %w", cfg.User, cfg.Host, cfg.Port, cfg.Name, err)
	}

	c := &Client{Pool: pool, cfg: cfg}

	if err := c.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping pg at %s:%d: %w", cfg.Host, cfg.Port, err)
	}
	if err := c.checkPgvector(ctx); err != nil {
		pool.Close()
		return nil, err
	}

	slog.Info("postgres connected",
		"host", cfg.Host,
		"port", cfg.Port,
		"database", cfg.Name,
		"max_conns", poolCfg.MaxConns,
		"statement_timeout", cfg.StatementTimeout,
	)
	return c, nil
}

// buildPoolConfig parses the DSN, applies pool sizing, and installs the
// statement_timeout runtime param. statement_timeout is set via RuntimeParams
// (sent as a startup parameter) rather than a BeforeAcquire hook: pgx v5
// deprecated BeforeAcquire in favor of PrepareConn, and RuntimeParams sets the
// value once per connection at handshake time with zero per-acquire SQL.
func buildPoolConfig(ctx context.Context, cfg Config) (*pgxpool.Config, error) {
	dsn := buildDSN(cfg)
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}

	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}
	if cfg.MinConns > 0 {
		poolCfg.MinConns = cfg.MinConns
	}
	if cfg.MaxConnLifetime > 0 {
		poolCfg.MaxConnLifetime = cfg.MaxConnLifetime
	}
	if cfg.MaxConnIdleTime > 0 {
		poolCfg.MaxConnIdleTime = cfg.MaxConnIdleTime
	}
	if cfg.HealthCheckPeriod > 0 {
		poolCfg.HealthCheckPeriod = cfg.HealthCheckPeriod
	}

	// Force a per-connection statement_timeout so an accidental long query can
	// never hold a pooled connection hostage. 30s default; 0 disables the guard
	// only when explicitly configured.
	if cfg.StatementTimeout > 0 {
		poolCfg.ConnConfig.RuntimeParams["statement_timeout"] = fmt.Sprintf("%d", cfg.StatementTimeout.Milliseconds())
	}

	_ = ctx // pgxpool.ParseConfig does not take a context; kept for API symmetry
	return poolCfg, nil
}

// buildDSN renders a key=value PostgreSQL connection string. The password is
// embedded only when set; sslmode is included so production can require TLS.
func buildDSN(cfg Config) string {
	dsn := fmt.Sprintf("host=%s port=%d dbname=%s user=%s", cfg.Host, cfg.Port, cfg.Name, cfg.User)
	if cfg.Password != "" {
		dsn += " password=" + cfg.Password
	}
	if cfg.SSLMode != "" {
		dsn += " sslmode=" + cfg.SSLMode
	}
	return dsn
}

// Ping verifies the pool can serve a connection. It is also the readiness probe
// backing /ready in later proposals.
func (c *Client) Ping(ctx context.Context) error {
	if err := c.Pool.Ping(ctx); err != nil {
		return err
	}
	return nil
}

// checkPgvector confirms the `vector` extension is installed. Business code
// (agent_memories.embedding) depends on it; failing here is better than failing
// mid-run.
func (c *Client) checkPgvector(ctx context.Context) error {
	const q = `SELECT extname FROM pg_extension WHERE extname = 'vector'`
	var ext string
	err := c.Pool.QueryRow(ctx, q).Scan(&ext)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w (host=%s:%d)", ErrPgvectorMissing, c.cfg.Host, c.cfg.Port)
	}
	if err != nil {
		return fmt.Errorf("check pgvector at %s:%d: %w", c.cfg.Host, c.cfg.Port, err)
	}
	return nil
}

// Close releases the pool. It is idempotent and safe to call from a shutdown
// handler. pgxpool.Close blocks until in-flight queries finish; callers should
// honor a 30s shutdown deadline before forcing exit.
func (c *Client) Close() {
	if c.Pool == nil {
		return
	}
	c.Pool.Close()
	slog.Info("postgres pool closed", "host", c.cfg.Host, "port", c.cfg.Port)
}

// PoolStats returns a snapshot of pool counters for /metrics and debugging.
func (c *Client) PoolStats() *pgxpool.Stat {
	return c.Pool.Stat()
}

// ShutdownTimeout is the deadline a main loop should give Close to drain. Kept
// here so every binary agrees on the graceful-shutdown window.
const ShutdownTimeout = 30 * time.Second
