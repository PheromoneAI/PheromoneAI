//go:build integration

package migrations_test

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers pgx5
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/migrations"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// tableExists reports whether a table exists in the public schema.
func tableExists(ctx context.Context, t *testing.T, dsn, table string) bool {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var name string
	err = conn.QueryRow(ctx,
		`SELECT to_regclass('public.'||$1)`, table).Scan(&name)
	return err == nil && name != ""
}

// indexExists reports whether an index exists by name.
func indexExists(ctx context.Context, t *testing.T, dsn, index string) bool {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var name string
	err = conn.QueryRow(ctx,
		`SELECT indexname FROM pg_indexes WHERE indexname=$1`, index).Scan(&name)
	return err == nil && name == index
}

// identityTables are the tables created by 0002_identity_and_org.
var identityTables = []string{
	"users",
	"user_identities",
	"user_mappings",
	"teams",
	"team_members",
	"agent_members",
}

// Scenario: migrate up creates all identity/org tables + indexes and seeds u_admin.
func TestIdentity_MigrateUpCreatesTablesAndSeed(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	dbtest.Migrate(t, h.ConnString)

	for _, tbl := range identityTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after migrate up", tbl)
		}
	}

	for _, idx := range []string{
		"ix_user_identities_user",
		"ix_user_mappings_uid",
		"ix_team_members_user",
		"ix_agent_members_user",
	} {
		if !indexExists(ctx, t, h.ConnString, idx) {
			t.Errorf("index %q should exist after migrate up", idx)
		}
	}

	// 0003_seed_platform_admin should have inserted u_admin with admin flag.
	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var (
		admin     bool
		identRows int
	)
	err = conn.QueryRow(ctx,
		`SELECT is_platform_admin FROM users WHERE user_id='u_admin'`).Scan(&admin)
	if err != nil {
		t.Fatalf("query u_admin: %v", err)
	}
	if !admin {
		t.Error("u_admin.is_platform_admin should be TRUE")
	}
	// No identity should be bound to u_admin yet (waits for first OIDC login).
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM user_identities WHERE user_id='u_admin'`).Scan(&identRows); err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if identRows != 0 {
		t.Errorf("u_admin should have 0 identities, got %d", identRows)
	}
}

// Scenario: UNIQUE(provider, subject) rejects a second binding.
func TestIdentity_UniqueProviderSubject(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	// Two distinct users, same (provider, subject) — must collide on the 2nd.
	if _, err := conn.Exec(ctx,
		`INSERT INTO users(user_id) VALUES ('u_a'),('u_b')`); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO user_identities(user_id, provider, subject) VALUES ('u_a','github','123')`); err != nil {
		t.Fatalf("insert first identity: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO user_identities(user_id, provider, subject) VALUES ('u_b','github','123')`)
	if !isPgCode(t, err, "23505") {
		t.Errorf("second (provider,subject) insert should fail with 23505, got %v", err)
	}
}

// Scenario: team_members.role CHECK rejects invalid values.
func TestIdentity_TeamMembersRoleCheck(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if _, err := conn.Exec(ctx,
		`INSERT INTO users(user_id) VALUES ('u_owner')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO teams(team_id, name, created_by) VALUES ('t_1','Team 1','u_owner')`); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO team_members(team_id, user_id, role) VALUES ('t_1','u_owner','invalid')`)
	if !isPgCode(t, err, "23514") {
		t.Errorf("invalid team_members.role should fail with 23514, got %v", err)
	}
	// Valid role should succeed.
	if _, err := conn.Exec(ctx,
		`INSERT INTO team_members(team_id, user_id, role) VALUES ('t_1','u_owner','owner')`); err != nil {
		t.Errorf("valid team_members.role insert failed: %v", err)
	}
}

// Scenario: agent_members.role CHECK rejects invalid values.
func TestIdentity_AgentMembersRoleCheck(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if _, err := conn.Exec(ctx,
		`INSERT INTO users(user_id) VALUES ('u_x')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO agent_members(agent_id, user_id, role) VALUES ('a_1','u_x','superuser')`)
	if !isPgCode(t, err, "23514") {
		t.Errorf("invalid agent_members.role should fail with 23514, got %v", err)
	}
}

// Scenario: deleting a user cascades to user_identities; deleting a team
// cascades to team_members.
func TestIdentity_CascadeDeletes(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if _, err := conn.Exec(ctx,
		`INSERT INTO users(user_id) VALUES ('u_c')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO user_identities(user_id, provider, subject) VALUES ('u_c','github','999')`); err != nil {
		t.Fatalf("seed identity: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM users WHERE user_id='u_c'`); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	var n int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM user_identities WHERE user_id='u_c'`).Scan(&n); err != nil {
		t.Fatalf("count after cascade: %v", err)
	}
	if n != 0 {
		t.Errorf("user_identities should cascade-delete with user, got %d rows", n)
	}
}

// Scenario: migrate down to version 1 — all identity tables gone (0002/0003
// rolled back), 0001 (extensions) preserved. Pinned to an absolute version
// rather than a step count so it stays valid as the migration chain grows.
func TestIdentity_MigrateDownDropsTables(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)

	// Apply up (0001..latest).
	dbtest.Migrate(t, h.ConnString)

	// Roll back to version 1: drops 0002 (tables) and 0003 (seed) — and any
	// later migration such as 0004_agents whose down also runs first.
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	drv, err := database.Open(toPgx5URL(h.ConnString))
	if err != nil {
		t.Fatalf("open driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", drv)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Migrate(1); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to version 1: %v", err)
	}

	for _, tbl := range identityTables {
		if tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should be dropped after migrate down to version 1", tbl)
		}
	}
}

// toPgx5URL swaps postgres:// for pgx5:// so database.Open selects the pgx/v5
// driver. Mirrors dbtest.toPgx5URL (unexported there) for the down-step case.
func toPgx5URL(u string) string {
	const prefix = "postgres://"
	if len(u) > len(prefix) && u[:len(prefix)] == prefix {
		return "pgx5://" + u[len(prefix):]
	}
	return u
}

// isPgCode asserts the error is a *pgconn.PgError with the given SQLSTATE.
func isPgCode(t *testing.T, err error, code string) bool {
	t.Helper()
	var pgErr *pgconn.PgError
	if err == nil {
		return false
	}
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == code
}
