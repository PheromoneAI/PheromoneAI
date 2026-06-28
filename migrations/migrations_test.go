//go:build integration

package migrations_test

import (
	"context"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers pgx5
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/agentmesh/agentmesh/migrations"
	"github.com/agentmesh/agentmesh/test/dbtest"
)

// extensionExists queries pg_extension for the named extension via a raw pgx
// connection to the test database.
func extensionExists(ctx context.Context, t *testing.T, dsn, ext string) bool {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var name string
	err = conn.QueryRow(ctx, `SELECT extname FROM pg_extension WHERE extname=$1`, ext).Scan(&name)
	return err == nil && name == ext
}

// Scenario: migrate up 启用 vector + uuid-ossp 扩展。
func TestMigrate_UpEnablesExtensions(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	dbtest.Migrate(t, h.ConnString)

	if !extensionExists(ctx, t, h.ConnString, "vector") {
		t.Error("vector extension should exist after migrate up")
	}
	if !extensionExists(ctx, t, h.ConnString, "uuid-ossp") {
		t.Error("uuid-ossp extension should exist after migrate up")
	}
}

// Scenario: migrate down 1 回滚 0001_init → 扩展被删除（双向回归）。
func TestMigrate_DownDropsExtensions(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	// Apply up first.
	dbtest.Migrate(t, h.ConnString)

	// Roll back the single migration.
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	dbDriver, err := database.Open(pgx5URL(h.ConnString))
	if err != nil {
		t.Fatalf("open driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", dbDriver)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	if err := m.Down(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down: %v", err)
	}
	_, _ = m.Close()

	if extensionExists(ctx, t, h.ConnString, "vector") {
		t.Error("vector extension should be dropped after migrate down")
	}
	if extensionExists(ctx, t, h.ConnString, "uuid-ossp") {
		t.Error("uuid-ossp extension should be dropped after migrate down")
	}
}

// Scenario: migrate up 幂等 — 重复跑不报错（ErrNoChange 被吞）。
func TestMigrate_UpIdempotent(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	dbtest.Migrate(t, h.ConnString)
	dbtest.Migrate(t, h.ConnString) // second run must not fail
}

// pgx5URL swaps postgres:// for pgx5:// so database.Open selects the pgx/v5
// driver.
func pgx5URL(u string) string {
	const prefix = "postgres://"
	if len(u) > len(prefix) && u[:len(prefix)] == prefix {
		return "pgx5://" + u[len(prefix):]
	}
	return u
}
