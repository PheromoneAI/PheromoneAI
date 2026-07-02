//go:build integration

package migrations_test

import (
	"context"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/migrations"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// runtimeTables are the tables created by 0005_runs_and_runtime.
var runtimeTables = []string{
	"runs",
	"threads_meta",
	"run_events",
	"feedback",
	"run_approvals",
	"thread_data",
	"company_config",
}

// runtimeIndexes are the indexes created by 0005 (sampled: the two partial
// queue/heartbeat indexes, the eval expression index, and one per child table).
var runtimeIndexes = []string{
	"ix_runs_fetch",
	"ix_runs_heartbeat",
	"ix_runs_thread",
	"ix_runs_assistant",
	"ix_runs_caller",
	"ix_runs_a2a_session",
	"ix_runs_eval",
	"ix_threads_assistant",
	"ix_threads_user",
	"ix_threads_uid",
	"ix_threads_type",
	"ix_run_events_run",
	"ix_run_events_thread",
	"ix_feedback_run",
	"ix_feedback_assistant",
	"ix_approvals_run",
	"ix_approvals_agent",
	"ix_approvals_uid",
	"ix_approvals_pending",
	"ix_thread_data_uid",
}

// Scenario: migrate up creates all runtime tables + indexes.
func TestRuns_MigrateUpCreatesTablesAndIndexes(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	for _, tbl := range runtimeTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after migrate up", tbl)
		}
	}
	for _, idx := range runtimeIndexes {
		if !indexExists(ctx, t, h.ConnString, idx) {
			t.Errorf("index %q should exist after migrate up", idx)
		}
	}
}

// Scenario: runs CHECK constraints reject invalid status / source.
func TestRuns_CheckConstraints(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	// Seed a valid run baseline (assistant_id has no FK, so any value is fine).
	if _, err := conn.Exec(ctx,
		`INSERT INTO runs(run_id, thread_id, assistant_id) VALUES ('r_ok','t_ok','a_ok')`); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	for _, c := range []struct {
		col   string
		value string
	}{
		{"status", "garbage"},
		{"source", "carrier-pigeon"},
	} {
		_, err := conn.Exec(ctx,
			`INSERT INTO runs(run_id, thread_id, assistant_id, `+c.col+`) VALUES ('r_'||$1,'t',$1,$1)`,
			c.value)
		if !isPgCode(t, err, "23514") {
			t.Errorf("invalid runs.%s=%q should fail with 23514, got %v", c.col, c.value, err)
		}
	}

	// threads_meta.thread_type CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO threads_meta(thread_id, assistant_id, thread_type) VALUES ('t_bad','a','mailbox')`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid thread_type should fail with 23514, got %v", err)
	}

	// run_events.event_type CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO run_events(run_id, thread_id, event_type, seq) VALUES ('r_ok','t_ok','vomit',1)`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid event_type should fail with 23514, got %v", err)
	}

	// feedback.rating CHECK: 0 and 6 rejected, 1 and 5 accepted, NULL accepted.
	for _, bad := range []int16{0, 6} {
		_, err := conn.Exec(ctx,
			`INSERT INTO feedback(run_id, thread_id, assistant_id, rating) VALUES ('r_ok','t_ok','a_ok',$1)`, bad)
		if !isPgCode(t, err, "23514") {
			t.Errorf("feedback.rating=%d should fail with 23514, got %v", bad, err)
		}
	}
	for _, ok := range []int16{1, 5} {
		if _, err := conn.Exec(ctx,
			`INSERT INTO feedback(run_id, thread_id, assistant_id, rating) VALUES ('r_ok','t_ok','a_ok',$1)`, ok); err != nil {
			t.Errorf("feedback.rating=%d should be accepted, got %v", ok, err)
		}
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO feedback(run_id, thread_id, assistant_id, rating) VALUES ('r_ok','t_ok','a_ok', NULL)`); err != nil {
		t.Errorf("feedback.rating=NULL should be accepted, got %v", err)
	}

	// run_approvals.status CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO run_approvals(run_id, thread_id, tool_name, tool_input, status, agent_id)
		 VALUES ('r_ok','t_ok','search','{}'::jsonb,'maybe','a_ok')`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid approval status should fail with 23514, got %v", err)
	}
}

// Scenario: company_config is seeded with the 5 platform defaults, and
// default_model is JSON null (awaiting the model-management proposal).
func TestRuns_CompanyConfigSeeded(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM company_config`).Scan(&n); err != nil {
		t.Fatalf("count company_config: %v", err)
	}
	if n < 5 {
		t.Errorf("company_config should have >=5 seeded rows, got %d", n)
	}

	for _, key := range []string{
		"default_model",
		"max_concurrent_subagents",
		"memory_retention_days",
		"session_idle_timeout_hours",
		"agent_delete_retention_days",
	} {
		var exists bool
		if err := conn.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM company_config WHERE config_key=$1)`, key).Scan(&exists); err != nil {
			t.Fatalf("check config_key %q: %v", key, err)
		}
		if !exists {
			t.Errorf("company_config key %q should be seeded", key)
		}
	}

	// default_model must be the JSON null value ('null'::jsonb), which is a
	// non-NULL JSONB scalar whose text form is 'null' — NOT a SQL NULL. This is
	// distinct from a missing column value; it signals "no default model yet"
	// until team_models lands.
	var txt string
	if err := conn.QueryRow(ctx,
		`SELECT config_value::text FROM company_config WHERE config_key='default_model'`).Scan(&txt); err != nil {
		t.Fatalf("read default_model: %v", err)
	}
	if txt != "null" {
		t.Errorf("default_model config_value should be JSON null ('null'), got %q", txt)
	}

	// max_concurrent_subagents must be JSON number 3.
	var val int
	if err := conn.QueryRow(ctx,
		`SELECT (config_value::text)::int FROM company_config WHERE config_key='max_concurrent_subagents'`).Scan(&val); err != nil {
		t.Fatalf("read max_concurrent_subagents: %v", err)
	}
	if val != 3 {
		t.Errorf("max_concurrent_subagents should be 3, got %d", val)
	}
}

// Scenario: assistant_id has NO FK — a run can reference a nonexistent Agent
// (audit retention survives Agent purge). Inserting a dangling assistant_id
// must NOT raise a foreign-key violation.
func TestRuns_AssistantIdHasNoFK(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if _, err := conn.Exec(ctx,
		`INSERT INTO runs(run_id, thread_id, assistant_id) VALUES ('r_dangle','t_dangle','a_does_not_exist')`); err != nil {
		t.Errorf("runs.assistant_id has no FK; dangling insert should succeed, got %v", err)
	}
}

// Scenario: the D5 §5.4 Advisory-Lock fetch CTE runs without syntax error and
// returns at most one row. With no pending run it returns zero rows; with one
// pending run it atomically flips it to running under FOR UPDATE SKIP LOCKED.
func TestRuns_AdvisoryLockFetchCTE(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	// Seed three pending runs across two threads. r_high is the highest-priority
	// pending run; r_blocked shares its thread (th_b) but has lower priority, so
	// once r_high is fetched th_b has a running run and r_blocked must be skipped
	// (thread-level mutual exclusion). r_low is the only eligible run on the
	// second fetch.
	for _, r := range []struct {
		runID, thread string
		priority      int
	}{
		{"r_low", "th_a", 1},
		{"r_high", "th_b", 9},
		{"r_blocked", "th_b", 5}, // same thread as r_high -> skipped while r_high runs
	} {
		if _, err := conn.Exec(ctx,
			`INSERT INTO runs(run_id, thread_id, assistant_id, priority) VALUES ($1,$2,'a',$3)`,
			r.runID, r.thread, r.priority); err != nil {
			t.Fatalf("seed run %s: %v", r.runID, err)
		}
	}

	// D5 §5.4 fetch CTE: pick the highest-priority pending run whose thread has
	// no running run, atomically mark it running, return it.
	const fetchSQL = `
		WITH next_task AS (
			SELECT run_id FROM runs
			WHERE status = 'pending'
			  AND NOT EXISTS (
			      SELECT 1 FROM runs AS r2
			      WHERE r2.thread_id = runs.thread_id
			        AND r2.status = 'running'
			  )
			ORDER BY priority DESC, created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE runs SET
			status = 'running',
			worker_id = $1,
			last_heartbeat_time = NOW()
		FROM next_task
		WHERE runs.run_id = next_task.run_id
		RETURNING runs.run_id`

	var got string
	err = conn.QueryRow(ctx, fetchSQL, "worker-1").Scan(&got)
	if err != nil {
		t.Fatalf("advisory-lock fetch CTE should execute, got %v", err)
	}
	if got != "r_high" {
		t.Errorf("fetch should return highest-priority pending run r_high, got %q", got)
	}

	// Second fetch: r_high's thread (th_b) now has a running run, so r_blocked
	// must be skipped; only r_low (th_a) is eligible.
	if err := conn.QueryRow(ctx, fetchSQL, "worker-1").Scan(&got); err != nil {
		t.Fatalf("second fetch CTE should execute, got %v", err)
	}
	if got != "r_low" {
		t.Errorf("fetch should skip the running thread and return r_low, got %q", got)
	}

	// Third fetch: no eligible pending run -> pgx.ErrNoRows.
	err = conn.QueryRow(ctx, fetchSQL, "worker-1").Scan(&got)
	if err != pgx.ErrNoRows {
		t.Errorf("third fetch with no eligible run should return ErrNoRows, got %v", err)
	}
}

// Scenario: migrate down rolls back 0005 — all runtime tables gone but 0004
// tables (agents) survive. Uses Migrate(1) to step back to version 4, not
// Steps(-N), so the assertion stays robust as the migration chain grows.
func TestRuns_MigrateDownDropsTables(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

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

	// Roll back exactly to version 4 (the 0004_agents state).
	if err := m.Migrate(4); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to v4: %v", err)
	}

	for _, tbl := range runtimeTables {
		if tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should be dropped after migrate down to v4", tbl)
		}
	}
	// 0004 tables survive.
	for _, tbl := range []string{"agents", "agent_api_tokens", "agent_memories"} {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should survive migrate down to v4", tbl)
		}
	}
}

// Scenario: migrate down then up again is clean (full reversibility).
func TestRuns_MigrateDownThenUp(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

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

	if err := m.Migrate(4); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to v4: %v", err)
	}
	// Re-apply everything.
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up after down: %v", err)
	}
	for _, tbl := range runtimeTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after re-migrate up", tbl)
		}
	}
}
