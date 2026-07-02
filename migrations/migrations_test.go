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

	"github.com/PheromoneAI/pheromoneai/migrations"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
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

// newMigrate builds a golang-migrate instance over the embedded migrations for
// the given database URL. The caller owns Close.
func newMigrate(t *testing.T, dbURL string) *migrate.Migrate {
	t.Helper()
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	dbDriver, err := database.Open(pgx5URL(dbURL))
	if err != nil {
		t.Fatalf("open driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", dbDriver)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	return m
}

// Scenario: migration 0016 backfills status='published' for existing enabled
// rows (and builtin skills), leaves others pending. We step up to 0015, insert
// pre-0016 rows (no status column yet), then step 0016 and assert the backfill.
func TestMigrate_0016_BackfillsStatus(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	// Step up to 0015 (15 migrations), stopping just before 0016.
	m := newMigrate(t, h.ConnString)
	defer func() { _, _ = m.Close() }()
	if err := m.Steps(15); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("step up to 0015: %v", err)
	}

	// Insert pre-0016 rows. skills_registry has no status column yet.
	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	// skill: enabled builtin → should backfill to published.
	// skill: enabled organization → should backfill to published (enabled=TRUE).
	// skill: disabled organization → should stay pending (default).
	_, err = conn.Exec(ctx, `
INSERT INTO skills_registry (skill_id, name, skill_source, storage_url, enabled) VALUES
  ('sk_builtin',  'skill-builtin',  'builtin',      's3://b/sk1', TRUE),
  ('sk_org_on',   'skill-org-on',   'organization', 's3://b/sk2', TRUE),
  ('sk_org_off',  'skill-org-off',  'organization', 's3://b/sk3', FALSE)
`)
	if err != nil {
		t.Fatalf("insert skills: %v", err)
	}
	// mcp: enabled → published; disabled → pending. mcp_servers has no
	// status/created_by columns yet.
	_, err = conn.Exec(ctx, `
INSERT INTO mcp_servers (mcp_server_id, name, transport_type, enabled) VALUES
  ('mcp_on',  'mcp-on',  'stdio', TRUE),
  ('mcp_off', 'mcp-off', 'stdio', FALSE)
`)
	if err != nil {
		t.Fatalf("insert mcps: %v", err)
	}

	// Apply 0016.
	if err := m.Steps(1); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("step up 0016: %v", err)
	}

	// Assert backfill.
	cases := []struct {
		table, id string
		want      string
	}{
		{"skills_registry", "sk_builtin", "published"},
		{"skills_registry", "sk_org_on", "published"},
		{"skills_registry", "sk_org_off", "pending"},
		{"mcp_servers", "mcp_on", "published"},
		{"mcp_servers", "mcp_off", "pending"},
	}
	for _, tc := range cases {
		var got string
		var col string
		if tc.table == "skills_registry" {
			col = "skill_id"
		} else {
			col = "mcp_server_id"
		}
		err := conn.QueryRow(ctx,
			"SELECT status FROM "+tc.table+" WHERE "+col+"=$1", tc.id).Scan(&got)
		if err != nil {
			t.Fatalf("query %s %s: %v", tc.table, tc.id, err)
		}
		if got != tc.want {
			t.Errorf("%s %s status=%s, want %s", tc.table, tc.id, got, tc.want)
		}
	}

	// mcp_servers.created_by column should now exist (0004 omitted it).
	var createdBy *string
	err = conn.QueryRow(ctx, "SELECT created_by FROM mcp_servers WHERE mcp_server_id=$1", "mcp_on").Scan(&createdBy)
	if err != nil {
		t.Fatalf("query mcp created_by: %v", err)
	}
	if createdBy != nil {
		t.Errorf("mcp created_by=%v, want nil (not set by backfill)", createdBy)
	}
}

// Scenario: migration 0016 down drops the new columns (reversible). Full up
// then a single down step must succeed and the status column must be gone.
func TestMigrate_0016_DownReversible(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	// Full up.
	m := newMigrate(t, h.ConnString)
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}

	// Roll back the single 0016 migration.
	if err := m.Steps(-1); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("step down 0016: %v", err)
	}

	// status column must be gone on both tables.
	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	for _, table := range []string{"skills_registry", "mcp_servers"} {
		var n int
		// pg_attribute join: column exists check.
		err := conn.QueryRow(ctx, `
SELECT COUNT(*) FROM information_schema.columns
WHERE table_name=$1 AND column_name='status'`, table).Scan(&n)
		if err != nil {
			t.Fatalf("query columns %s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("%s.status column still exists after 0016 down", table)
		}
	}

	// users ban columns must be gone.
	var n int
	err = conn.QueryRow(ctx, `
SELECT COUNT(*) FROM information_schema.columns
WHERE table_name='users' AND column_name='is_banned'`).Scan(&n)
	if err != nil {
		t.Fatalf("query users is_banned: %v", err)
	}
	if n != 0 {
		t.Error("users.is_banned column still exists after 0016 down")
	}
}
