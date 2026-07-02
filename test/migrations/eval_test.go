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

// evalTables are the tables created by 0006_eval_and_channels.
var evalTables = []string{
	"eval_templates",
	"eval_scenarios",
	"eval_runs",
	"eval_run_results",
	"eval_step_results",
	"eval_share_links",
	"platform_channels",
	"channel_routes",
}

// evalIndexes samples the indexes created by 0006 (one per table + the partial
// in-flight index + UNIQUE indexes resolved by name).
var evalIndexes = []string{
	"ix_eval_templates_category",
	"ix_eval_templates_source",
	"ix_eval_scenarios_agent",
	"ix_eval_scenarios_created_by",
	"ix_eval_runs_scenario",
	"ix_eval_runs_agent",
	"ix_eval_runs_status",
	"ix_eval_run_results_run",
	"ix_eval_step_results_result",
	"ix_eval_share_expires",
	"ix_eval_share_run",
	"ix_routes_agent",
}

// seedEvalAgent inserts the minimal 0002+0004 rows an eval scenario depends on
// and returns the seeded agent_id.
func seedEvalAgent(ctx context.Context, t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	teamID, userID := seedTeamAndUser(ctx, t, conn)
	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_ev','Eval Agent',$1,$2)`,
		teamID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	return "a_ev"
}

// Scenario: migrate up creates all eval/channel tables + indexes.
func TestEval_MigrateUpCreatesTablesAndIndexes(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	for _, tbl := range evalTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after migrate up", tbl)
		}
	}
	for _, idx := range evalIndexes {
		if !indexExists(ctx, t, h.ConnString, idx) {
			t.Errorf("index %q should exist after migrate up", idx)
		}
	}
}

// Scenario: the 3 builtin templates are seeded, each with a scenario_json that
// contains a steps array (with assertions).
func TestEval_BuiltinTemplatesSeeded(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	for _, tpl := range []struct {
		id, name string
	}{
		{"tpl-builtin-happy-path", "内容改写全流程"},
		{"tpl-builtin-boundary", "边界拒绝测试"},
		{"tpl-builtin-retry", "敏感词自动重试"},
	} {
		var source, gotName string
		var stepsLen int
		err := conn.QueryRow(ctx,
			`SELECT source, name, jsonb_array_length(scenario_json->'steps')
			   FROM eval_templates WHERE template_id=$1`, tpl.id).Scan(&source, &gotName, &stepsLen)
		if err != nil {
			t.Fatalf("template %q not seeded: %v", tpl.id, err)
		}
		if source != "builtin" {
			t.Errorf("template %q source should be builtin, got %q", tpl.id, source)
		}
		if gotName != tpl.name {
			t.Errorf("template %q name should be %q, got %q", tpl.id, tpl.name, gotName)
		}
		if stepsLen < 1 {
			t.Errorf("template %q scenario_json.steps should be a non-empty array, got len %d", tpl.id, stepsLen)
		}
		// Each step must carry assertions.
		var assertionsNull bool
		if err := conn.QueryRow(ctx,
			`SELECT (scenario_json->'steps'->0->'assertions') IS NULL FROM eval_templates WHERE template_id=$1`,
			tpl.id).Scan(&assertionsNull); err != nil {
			t.Fatalf("check assertions for %q: %v", tpl.id, err)
		}
		if assertionsNull {
			t.Errorf("template %q first step should have an assertions array", tpl.id)
		}
	}

	// Only builtin templates are seeded by 0007.
	var n int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM eval_templates`).Scan(&n); err != nil {
		t.Fatalf("count templates: %v", err)
	}
	if n != 3 {
		t.Errorf("exactly 3 builtin templates should be seeded, got %d", n)
	}
}

// Scenario: CHECK constraints reject invalid source / status values across the
// eval tables.
func TestEval_CheckConstraints(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	agentID := seedEvalAgent(ctx, t, conn)

	// eval_templates.source CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_templates(template_id, name, category, source, scenario_json)
		 VALUES ('tpl_x','X','cat','third-party','{}'::jsonb)`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid eval_templates.source should fail with 23514, got %v", err)
	}

	// Seed a scenario + eval_run for the status CHECKs.
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_scenarios(scenario_id, agent_id, name, steps_json, created_by)
		 VALUES ('sc_1',$1,'S','[]'::jsonb,'u_ev')`, agentID); err != nil {
		t.Fatalf("seed scenario: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_runs(eval_run_id, scenario_id, agent_id, snapshot_config, created_by)
		 VALUES ('er_1','sc_1',$1,'{}'::jsonb,'u_ev')`, agentID); err != nil {
		t.Fatalf("seed eval_run: %v", err)
	}

	// eval_runs.status CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_runs(eval_run_id, scenario_id, agent_id, snapshot_config, status, created_by)
		 VALUES ('er_bad','sc_1',$1,'{}'::jsonb,'finished','u_ev')`, agentID); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid eval_runs.status should fail with 23514, got %v", err)
	}

	// eval_run_results.status CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_run_results(result_id, eval_run_id, test_index, input_vars, status)
		 VALUES ('rr_bad','er_1',1,'{}'::jsonb,'maybe')`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid eval_run_results.status should fail with 23514, got %v", err)
	}

	// eval_step_results.status CHECK (needs a real result row first).
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_run_results(result_id, eval_run_id, test_index, input_vars)
		 VALUES ('rr_1','er_1',1,'{}'::jsonb)`); err != nil {
		t.Fatalf("seed result: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_step_results(step_result_id, result_id, step_order, status)
		 VALUES ('sr_bad','rr_1',1,'maybe')`); err == nil ||
		!isPgCode(t, err, "23514") {
		t.Errorf("invalid eval_step_results.status should fail with 23514, got %v", err)
	}
}

// Scenario: UNIQUE constraints — (eval_run_id, test_index) and (result_id,
// step_order) reject duplicates; (channel_type, route_key) rejects duplicates.
func TestEval_UniqueConstraints(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	agentID := seedEvalAgent(ctx, t, conn)

	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_scenarios(scenario_id, agent_id, name, steps_json, created_by)
		 VALUES ('sc_u',$1,'S','[]'::jsonb,'u_ev')`, agentID); err != nil {
		t.Fatalf("seed scenario: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_runs(eval_run_id, scenario_id, agent_id, snapshot_config, created_by)
		 VALUES ('er_u','sc_u',$1,'{}'::jsonb,'u_ev')`, agentID); err != nil {
		t.Fatalf("seed eval_run: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_run_results(result_id, eval_run_id, test_index, input_vars)
		 VALUES ('rr_u','er_u',1,'{}'::jsonb)`); err != nil {
		t.Fatalf("seed result: %v", err)
	}
	// Duplicate (eval_run_id, test_index).
	_, err = conn.Exec(ctx,
		`INSERT INTO eval_run_results(result_id, eval_run_id, test_index, input_vars)
		 VALUES ('rr_dup','er_u',1,'{}'::jsonb)`)
	if !isPgCode(t, err, "23505") {
		t.Errorf("duplicate (eval_run_id, test_index) should fail with 23505, got %v", err)
	}

	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_step_results(step_result_id, result_id, step_order)
		 VALUES ('sr_u','rr_u',1)`); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	// Duplicate (result_id, step_order).
	_, err = conn.Exec(ctx,
		`INSERT INTO eval_step_results(step_result_id, result_id, step_order)
		 VALUES ('sr_dup','rr_u',1)`)
	if !isPgCode(t, err, "23505") {
		t.Errorf("duplicate (result_id, step_order) should fail with 23505, got %v", err)
	}

	// channel_routes UNIQUE(channel_type, route_key) — needs a platform_channel.
	if _, err := conn.Exec(ctx,
		`INSERT INTO platform_channels(channel_type, credential_json) VALUES ('feishu','{}'::jsonb)`); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO channel_routes(agent_id, channel_type, route_key) VALUES ($1,'feishu','rk1')`, agentID); err != nil {
		t.Fatalf("seed route: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO channel_routes(agent_id, channel_type, route_key) VALUES ($1,'feishu','rk1')`, agentID)
	if !isPgCode(t, err, "23505") {
		t.Errorf("duplicate (channel_type, route_key) should fail with 23505, got %v", err)
	}
}

// Scenario: CASCADE — deleting an eval_run removes its run_results and their
// step_results; deleting an agent removes its scenarios and runs.
func TestEval_CascadeDeletes(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// seedEvalAgent creates agent 'a_ev'; the cascade assertions below reference
	// it by that literal id.
	seedEvalAgent(ctx, t, conn)

	for _, s := range []string{
		`INSERT INTO eval_scenarios(scenario_id, agent_id, name, steps_json, created_by) VALUES ('sc_c','a_ev','S','[]'::jsonb,'u_ev')`,
		`INSERT INTO eval_runs(eval_run_id, scenario_id, agent_id, snapshot_config, created_by) VALUES ('er_c','sc_c','a_ev','{}'::jsonb,'u_ev')`,
		`INSERT INTO eval_run_results(result_id, eval_run_id, test_index, input_vars) VALUES ('rr_c','er_c',1,'{}'::jsonb)`,
		`INSERT INTO eval_step_results(step_result_id, result_id, step_order) VALUES ('sr_c','rr_c',1)`,
		`INSERT INTO eval_share_links(share_token, eval_run_id, created_by, expires_at) VALUES ('tok_c','er_c','u_ev', NOW() + INTERVAL '1 day')`,
	} {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("seed cascade (%q): %v", s, err)
		}
	}

	// Delete the eval_run -> results, step_results, share_links cascade away.
	if _, err := conn.Exec(ctx, `DELETE FROM eval_runs WHERE eval_run_id='er_c'`); err != nil {
		t.Fatalf("delete eval_run: %v", err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM eval_run_results WHERE eval_run_id='er_c'`,
		`SELECT count(*) FROM eval_step_results WHERE result_id='rr_c'`,
		`SELECT count(*) FROM eval_share_links WHERE eval_run_id='er_c'`,
	} {
		var n int
		if err := conn.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("count after eval_run cascade: %v", err)
		}
		if n != 0 {
			t.Errorf("cascade from eval_run delete should clear dependents, got %d for %q", n, q)
		}
	}
	// The scenario survives (no cascade from run to scenario).
	var scN int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM eval_scenarios WHERE scenario_id='sc_c'`).Scan(&scN); err != nil {
		t.Fatalf("count scenario: %v", err)
	}
	if scN != 1 {
		t.Errorf("scenario should survive eval_run delete, got %d", scN)
	}

	// Delete the agent -> scenarios and runs cascade away (agent is the root).
	if _, err := conn.Exec(ctx, `DELETE FROM agents WHERE agent_id='a_ev'`); err != nil {
		t.Fatalf("delete agent: %v", err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM eval_scenarios WHERE agent_id='a_ev'`,
		`SELECT count(*) FROM eval_runs WHERE agent_id='a_ev'`,
	} {
		var n int
		if err := conn.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("count after agent cascade: %v", err)
		}
		if n != 0 {
			t.Errorf("cascade from agent delete should clear scenarios+runs, got %d for %q", n, q)
		}
	}
}

// Scenario: eval_scenarios.template_id has NO FK — a scenario can reference a
// nonexistent template (template may be deleted independently).
func TestEval_ScenarioTemplateIdHasNoFK(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	agentID := seedEvalAgent(ctx, t, conn)

	if _, err := conn.Exec(ctx,
		`INSERT INTO eval_scenarios(scenario_id, agent_id, name, template_id, steps_json, created_by)
		 VALUES ('sc_nf',$1,'S','tpl_does_not_exist','[]'::jsonb,'u_ev')`, agentID); err != nil {
		t.Errorf("eval_scenarios.template_id has no FK; dangling insert should succeed, got %v", err)
	}
}

// Scenario: migrate down rolls back 0007 + 0006 — all eval/channel tables gone
// and the 3 seeded templates removed, but 0005 tables (runs) survive. Uses
// Migrate(5) to pin the target version (robust as the chain grows).
func TestEval_MigrateDownDropsTables(t *testing.T) {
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

	// Roll back to version 5 (the 0005_runs_and_runtime state): reverses both
	// 0007 (seed) and 0006 (tables).
	if err := m.Migrate(5); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to v5: %v", err)
	}

	for _, tbl := range evalTables {
		if tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should be dropped after migrate down to v5", tbl)
		}
	}
	// 0005 tables survive.
	for _, tbl := range []string{"runs", "threads_meta", "company_config", "agents"} {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should survive migrate down to v5", tbl)
		}
	}
}

// Scenario: migrate down then up again is clean (full reversibility, including
// re-seeding the 3 builtin templates).
func TestEval_MigrateDownThenUp(t *testing.T) {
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

	if err := m.Migrate(5); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to v5: %v", err)
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up after down: %v", err)
	}
	for _, tbl := range evalTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after re-migrate up", tbl)
		}
	}
	// Templates re-seeded.
	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM eval_templates WHERE source='builtin'`).Scan(&n); err != nil {
		t.Fatalf("count builtin templates after re-up: %v", err)
	}
	if n != 3 {
		t.Errorf("3 builtin templates should be re-seeded after re-up, got %d", n)
	}
}
