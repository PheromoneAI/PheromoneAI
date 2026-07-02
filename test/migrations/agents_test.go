//go:build integration

package migrations_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/migrations"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// agentTables are the tables created by 0004_agents.
var agentTables = []string{
	"agents",
	"agent_api_tokens",
	"skills_registry",
	"mcp_servers",
	"agent_skills",
	"agent_mcp_servers",
	"agent_memories",
	"agent_quotas",
	"agent_channels",
}

// seedTeamAndUser inserts the minimal 0002 rows an agents row depends on and
// returns the seeded agent_id. Failures abort the test.
func seedTeamAndUser(ctx context.Context, t *testing.T, conn *pgx.Conn) (teamID, userID string) {
	t.Helper()
	teamID, userID = "t_ag", "u_ag"
	if _, err := conn.Exec(ctx, `INSERT INTO users(user_id) VALUES ($1)`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO teams(team_id, name, created_by) VALUES ($1,'Agents Team',$2)`,
		teamID, userID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	return teamID, userID
}

// Scenario: migrate up creates all agents-layer tables + indexes.
func TestAgents_MigrateUpCreatesTables(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	for _, tbl := range agentTables {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should exist after migrate up", tbl)
		}
	}
	for _, idx := range []string{
		"ix_agents_team",
		"ix_agents_status",
		"ix_agents_visibility",
		"ix_agents_team_name",
		"ix_tokens_agent",
		"ix_tokens_hash",
		"ix_skills_enabled",
		"ix_mcp_enabled",
		"ix_am_context",
		"ix_channels_agent",
	} {
		if !indexExists(ctx, t, h.ConnString, idx) {
			t.Errorf("index %q should exist after migrate up", idx)
		}
	}
}

// Scenario: agents CHECK constraints reject invalid status / visibility / effort.
func TestAgents_CheckConstraints(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	teamID, userID := seedTeamAndUser(ctx, t, conn)

	cases := []struct {
		col   string
		value string
	}{
		{"status", "garbage"},
		{"visibility", "everywhere"},
		{"reasoning_effort", "ultra"},
	}
	for _, c := range cases {
		_, err := conn.Exec(ctx,
			`INSERT INTO agents(agent_id, name, team_id, created_by, `+c.col+`) VALUES ('a_'||$2,'A',$1,$2,$3)`,
			teamID, userID, c.value)
		if !isPgCode(t, err, "23514") {
			t.Errorf("invalid agents.%s=%q should fail with 23514, got %v", c.col, c.value, err)
		}
	}

	// token_type, skill_source, mcp transport, load_strategy, quota window, memory_type.
	for _, q := range []struct {
		sql  string
		args []interface{}
	}{
		{`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_ok','A',$1,$2)`, []interface{}{teamID, userID}},
		{`INSERT INTO agent_api_tokens(id, agent_id, token_type) VALUES ('tok_1','a_ok','bearer')`, nil},
	} {
		if _, err := conn.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("seed for CHECK tests: %v", err)
		}
	}
	for _, bad := range []struct {
		sql  string
		args []interface{}
	}{
		{`INSERT INTO agent_api_tokens(id, agent_id, token_type) VALUES ('tok_x','a_ok','oauth')`, nil},
		{`INSERT INTO skills_registry(skill_id, name, skill_source, storage_url) VALUES ('s_x','s','evil','s3://x')`, nil},
		{`INSERT INTO mcp_servers(mcp_server_id, name, transport_type) VALUES ('m_x','m','grpc')`, nil},
		{`INSERT INTO agent_skills(agent_id, skill_id, load_strategy) VALUES ('a_ok','s_x','lazy')`, nil},
	} {
		// skills_registry / agent_skills need a real skill for the latter.
		if strings.Contains(bad.sql, "agent_skills") {
			if _, err := conn.Exec(ctx,
				`INSERT INTO skills_registry(skill_id, name, skill_source, storage_url) VALUES ('s_ok','skill_ok','builtin','s3://ok')`); err != nil {
				t.Fatalf("seed skill: %v", err)
			}
			_, err := conn.Exec(ctx, `INSERT INTO agent_skills(agent_id, skill_id, load_strategy) VALUES ('a_ok','s_ok','lazy')`)
			if !isPgCode(t, err, "23514") {
				t.Errorf("invalid load_strategy should fail with 23514, got %v", err)
			}
			continue
		}
		_, err := conn.Exec(ctx, bad.sql, bad.args...)
		if !isPgCode(t, err, "23514") {
			t.Errorf("CHECK should reject %q with 23514, got %v", bad.sql, err)
		}
	}

	// agent_quotas.window CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_quotas(agent_id, total_tokens_window) VALUES ('a_ok','year')`); err == nil || !isPgCode(t, err, "23514") {
		t.Errorf("invalid agent_quotas.total_tokens_window should fail with 23514, got %v", err)
	}
	// agent_memories.memory_type / fact_category CHECK.
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5) VALUES ('u1','a_ok','bogus','c','x')`); err == nil || !isPgCode(t, err, "23514") {
		t.Errorf("invalid memory_type should fail with 23514, got %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, fact_category, content, content_md5) VALUES ('u1','a_ok','fact','bogus','c','x')`); err == nil || !isPgCode(t, err, "23514") {
		t.Errorf("invalid fact_category should fail with 23514, got %v", err)
	}
}

// Scenario: partial unique index ix_agents_team_name — soft-delete frees the
// name so a same-team agent can reuse it.
func TestAgents_PartialUniqueNameReuseAfterSoftDelete(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	teamID, userID := seedTeamAndUser(ctx, t, conn)

	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_1','DupName',$1,$2)`,
		teamID, userID); err != nil {
		t.Fatalf("insert first agent: %v", err)
	}
	// Same name, same team, both active -> collide.
	_, err = conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_2','DupName',$1,$2)`,
		teamID, userID)
	if !isPgCode(t, err, "23505") {
		t.Errorf("duplicate active name should fail with 23505, got %v", err)
	}
	// Soft-delete the first; name is now reusable.
	if _, err := conn.Exec(ctx,
		`UPDATE agents SET deleted_at=NOW() WHERE agent_id='a_1'`); err != nil {
		t.Fatalf("soft-delete agent: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_2','DupName',$1,$2)`,
		teamID, userID); err != nil {
		t.Errorf("reusing name after soft-delete should succeed, got %v", err)
	}
}

// Scenario: CASCADE — deleting an agent removes its tokens, skills, mcp links,
// memories, quotas, channels, and agent_members rows.
func TestAgents_CascadeDeletes(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	teamID, userID := seedTeamAndUser(ctx, t, conn)

	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_c','C',$1,$2)`, teamID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	type seed struct {
		sql  string
		args []interface{}
	}
	for _, s := range []seed{
		{`INSERT INTO agent_api_tokens(id, agent_id, token_type) VALUES ('tok','a_c','bearer')`, nil},
		{`INSERT INTO skills_registry(skill_id, name, skill_source, storage_url) VALUES ('sk','SK','builtin','s3://sk')`, nil},
		{`INSERT INTO agent_skills(agent_id, skill_id) VALUES ('a_c','sk')`, nil},
		{`INSERT INTO mcp_servers(mcp_server_id, name, transport_type) VALUES ('mcp','MCP','stdio')`, nil},
		{`INSERT INTO agent_mcp_servers(agent_id, mcp_server_id) VALUES ('a_c','mcp')`, nil},
		{`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5) VALUES ('u_c','a_c','context','hi','x')`, nil},
		{`INSERT INTO agent_quotas(agent_id) VALUES ('a_c')`, nil},
		{`INSERT INTO agent_channels(agent_id, channel_type) VALUES ('a_c','feishu')`, nil},
		{`INSERT INTO agent_members(agent_id, user_id, role) VALUES ('a_c',$1,'admin')`, []interface{}{userID}},
	} {
		if _, err := conn.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("seed for cascade (%q): %v", s.sql, err)
		}
	}

	if _, err := conn.Exec(ctx, `DELETE FROM agents WHERE agent_id='a_c'`); err != nil {
		t.Fatalf("delete agent: %v", err)
	}

	// agents.* dependents should be gone (CASCADE), but the global hubs survive.
	for _, tbl := range []string{
		"agent_api_tokens",
		"agent_skills",
		"agent_mcp_servers",
		"agent_memories",
		"agent_quotas",
		"agent_channels",
	} {
		var n int
		if err := conn.QueryRow(ctx,
			`SELECT count(*) FROM `+tbl+` WHERE agent_id='a_c'`).Scan(&n); err != nil {
			t.Fatalf("count %s after cascade: %v", tbl, err)
		}
		if n != 0 {
			t.Errorf("%s should cascade-delete with agent, got %d rows", tbl, n)
		}
	}
	var amN int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM agent_members WHERE agent_id='a_c'`).Scan(&amN); err != nil {
		t.Fatalf("count agent_members after cascade: %v", err)
	}
	if amN != 0 {
		t.Errorf("agent_members should cascade-delete with agent (deferred FK), got %d rows", amN)
	}
	// Hubs untouched.
	for _, q := range []string{
		`SELECT count(*) FROM skills_registry WHERE skill_id='sk'`,
		`SELECT count(*) FROM mcp_servers WHERE mcp_server_id='mcp'`,
	} {
		var n int
		if err := conn.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("hub count: %v", err)
		}
		if n != 1 {
			t.Errorf("global hub should survive agent delete, got %d rows for %q", n, q)
		}
	}
}

// Scenario: agent_members deferred FK — inserting a member with a nonexistent
// agent_id now violates the FK (23503).
func TestAgents_AgentMembersFKRejectsDanglingAgent(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `INSERT INTO users(user_id) VALUES ('u_fk')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO agent_members(agent_id, user_id, role) VALUES ('a_nope','u_fk','read')`)
	if !isPgCode(t, err, "23503") {
		t.Errorf("agent_members with dangling agent_id should fail with 23503, got %v", err)
	}
}

// Scenario: pgvector — insert a fact memory with an embedding and run a cosine
// distance (=<=>) nearest-neighbour query.
func TestAgents_PgvectorInsertAndCosine(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	teamID, userID := seedTeamAndUser(ctx, t, conn)
	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_v','V',$1,$2)`, teamID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	// 1536-dim embeddings as literal vectors. A = unit vector along dim 0;
	// B = unit vector along dim 1 (orthogonal to A); query = same direction
	// as A. Under cosine distance (<=>) A must rank closer (dist ~0).
	dim := 1536
	aParts := make([]string, dim)
	bParts := make([]string, dim)
	qParts := make([]string, dim)
	for i := range dim {
		aParts[i], bParts[i], qParts[i] = "0", "0", "0"
	}
	aParts[0] = "1"
	bParts[1] = "1"
	qParts[0] = "1"
	aVec := "[" + strings.Join(aParts, ",") + "]"
	bVec := "[" + strings.Join(bParts, ",") + "]"
	qVec := "[" + strings.Join(qParts, ",") + "]"

	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5, embedding)
		 VALUES ('u_v','a_v','fact','A','md5a',$1::vector)`, aVec); err != nil {
		t.Fatalf("insert memory A: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5, embedding)
		 VALUES ('u_v','a_v','fact','B','md5b',$1::vector)`, bVec); err != nil {
		t.Fatalf("insert memory B: %v", err)
	}

	var topContent string
	var dist float64
	err = conn.QueryRow(ctx,
		`SELECT content, embedding <=> $1::vector AS d
		   FROM agent_memories
		  WHERE agent_id='a_v' AND memory_type='fact'
		  ORDER BY embedding <=> $1::vector
		  LIMIT 1`, qVec).Scan(&topContent, &dist)
	if err != nil {
		t.Fatalf("cosine query: %v", err)
	}
	if topContent != "A" {
		t.Errorf("nearest memory should be A (parallel to query), got %q (dist=%v)", topContent, dist)
	}
	if dist > 1e-9 {
		t.Errorf("A should have cosine distance ~0 to query, got %v", dist)
	}
}

// Scenario: agent_memories UNIQUE(uid, agent_id, memory_type, content_md5)
// rejects a duplicate fact row.
func TestAgents_MemoriesUniqueUpsert(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	teamID, userID := seedTeamAndUser(ctx, t, conn)
	if _, err := conn.Exec(ctx,
		`INSERT INTO agents(agent_id, name, team_id, created_by) VALUES ('a_u','U',$1,$2)`, teamID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5) VALUES ('u_u','a_u','fact','same','md5same')`); err != nil {
		t.Fatalf("insert first memory: %v", err)
	}
	_, err = conn.Exec(ctx,
		`INSERT INTO agent_memories(uid, agent_id, memory_type, content, content_md5) VALUES ('u_u','a_u','fact','same','md5same')`)
	if !isPgCode(t, err, "23505") {
		t.Errorf("duplicate (uid,agent,memory_type,content_md5) should fail with 23505, got %v", err)
	}
}

// Scenario: migrate down rolls back 0004 — all agents tables gone but 0002/0003
// tables survive. The agent_members FK is dropped (constraint no longer exists)
// while the table itself remains.
func TestAgents_MigrateDownDropsTables(t *testing.T) {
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
	// Roll back exactly to version 3 (the 0003_seed_platform_admin state): this
	// reverses the 0004_agents migration regardless of how many migrations
	// follow it. Migrate(N) pins the target version so the assertion stays
	// robust as the migration chain grows (Steps(-1) would only undo the
	// latest migration, which is no longer 0004).
	if err := m.Migrate(3); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down to v3: %v", err)
	}

	for _, tbl := range agentTables {
		if tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should be dropped after migrate down to v3", tbl)
		}
	}
	// 0002/0003 tables survive.
	for _, tbl := range []string{"users", "teams", "agent_members"} {
		if !tableExists(ctx, t, h.ConnString, tbl) {
			t.Errorf("table %q should survive migrate down to v3", tbl)
		}
	}
	// The deferred FK must be gone (agents no longer exists to reference).
	conn, err := pgx.Connect(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx,
		`SELECT count(*) FROM pg_constraint WHERE conname='fk_agent_members_agent'`).Scan(&n); err != nil {
		t.Fatalf("count constraint: %v", err)
	}
	if n != 0 {
		t.Errorf("fk_agent_members_agent should be dropped after migrate down to v3, still present")
	}
}
