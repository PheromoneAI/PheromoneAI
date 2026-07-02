//go:build integration

package pg_test

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

type pgURL struct {
	host, port, db, user, pass string
}

// parsePgURL extracts host/port/db/user/pass from a postgres:// URL. testcontainers
// returns this form; Open consumes key=value, so tests convert here.
func parsePgURL(raw string) (pgURL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return pgURL{}, err
	}
	out := pgURL{
		host: u.Hostname(),
		port: u.Port(),
		db:   strings.TrimPrefix(u.Path, "/"),
	}
	if u.User != nil {
		out.user = u.User.Username()
		out.pass, _ = u.User.Password()
	}
	return out, nil
}

// configFromConnString parses a postgres:// URL into a DatabaseConfig the way
// the real loader would, so Open exercises the same DSN-building path as prod.
func configFromConnString(t *testing.T, connStr string) config.DatabaseConfig {
	t.Helper()
	u, err := parsePgURL(connStr)
	if err != nil {
		t.Fatalf("parse %q: %v", connStr, err)
	}
	port, _ := strconv.Atoi(u.port)
	return config.DatabaseConfig{
		Host:              u.host,
		Port:              port,
		Name:              u.db,
		User:              u.user,
		Password:          u.pass,
		SSLMode:           "disable",
		MaxConns:          5,
		MinConns:          1,
		MaxConnLifetime:   time.Hour,
		MaxConnIdleTime:   30 * time.Minute,
		HealthCheckPeriod: time.Minute,
		StatementTimeout:  30 * time.Second,
	}
}

// Scenario: Open 连接可达的 PG → 返回 Client，Ping 通过。
func TestOpen_Ping(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString) // 0001_init creates the vector extension

	cfg := configFromConnString(t, h.ConnString)
	c, err := pg.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)

	if err := c.Ping(ctx); err != nil {
		t.Errorf("Ping after Open: %v", err)
	}
}

// Scenario: Open 后 pgvector 扩展已存在（migrate 创建）→ 不报错，且可用。
func TestOpen_PgvectorPresent(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	c, err := pg.Open(ctx, configFromConnString(t, h.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)

	// Open already checked the extension; additionally prove it is usable by
	// creating a vector column.
	_, err = c.Pool.Exec(ctx, `CREATE TEMP TABLE t (v vector(3))`)
	if err != nil {
		t.Fatalf("create vector table: %v", err)
	}
}

// Scenario: pgvector 未安装 → Open 返回 ErrPgvectorMissing。
func TestOpen_PgvectorMissing(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString) // create the extension first

	cfg := configFromConnString(t, h.ConnString)
	c, err := pg.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open (pre-drop): %v", err)
	}
	_, err = c.Pool.Exec(ctx, `DROP EXTENSION IF EXISTS vector CASCADE`)
	c.Close()
	if err != nil {
		t.Fatalf("drop extension: %v", err)
	}

	// Re-open: now the extension check must fail.
	_, err = pg.Open(ctx, cfg)
	if !errors.Is(err, pg.ErrPgvectorMissing) {
		t.Fatalf("expected ErrPgvectorMissing, got: %v", err)
	}
}

// Scenario: 不可达的 PG → Open 返回 error，消息含目标主机。
func TestOpen_Unreachable(t *testing.T) {
	ctx := context.Background()
	// Port 1 is reserved and refuses connections quickly.
	cfg := config.DatabaseConfig{
		Host: "127.0.0.1", Port: 1, Name: "x", User: "x",
		SSLMode: "disable", StatementTimeout: 5 * time.Second,
	}

	_, err := pg.Open(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for unreachable PG, got nil")
	}
	if !strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("error %q should mention host 127.0.0.1", err.Error())
	}
}

// Scenario: statement_timeout 通过 RuntimeParams 生效 — 超时查询被 PG 主动取消。
func TestOpen_StatementTimeout(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	cfg := configFromConnString(t, h.ConnString)
	cfg.StatementTimeout = 200 * time.Millisecond
	c, err := pg.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)

	// pg_sleep(1) must be killed by the 200ms statement_timeout.
	_, err = c.Pool.Exec(ctx, `SELECT pg_sleep(1)`)
	if err == nil {
		t.Fatal("expected statement_timeout to cancel pg_sleep(1), got nil")
	}
}
