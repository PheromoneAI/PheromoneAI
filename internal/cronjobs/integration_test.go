//go:build integration

package cronjobs_test

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/cronjobs"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newCronjobsDB migrates a fresh pgvector container and returns a CronjobStore
// + the raw pool for seed/assert SQL. All 7 tasks' tables (0002/0004/0005/0006/
// 0010/0013) are created by Migrate. Uses pg.Open so the pool matches the
// production config (statement_timeout, pgvector check) and shares the same
// Exec semantics as other store tests.
func newCronjobsDB(t *testing.T) (*pg.CronjobStore, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, h.ConnString))
	require.NoError(t, err)
	t.Cleanup(c.Close)
	return pg.NewCronjobStore(c.Pool), c.Pool
}

// dbConfig parses a postgres:// URL into a DatabaseConfig (mirrors pg_test's
// configFromConnString, which is not exported).
func dbConfig(t *testing.T, connStr string) config.DatabaseConfig {
	t.Helper()
	u, err := url.Parse(connStr)
	require.NoError(t, err)
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return config.DatabaseConfig{
		Host: u.Hostname(), Port: port, Name: trimSlash(u.Path), User: u.User.Username(),
		Password: pass, SSLMode: "disable", MaxConns: 5, MinConns: 1,
		MaxConnLifetime: time.Hour, MaxConnIdleTime: 30 * time.Minute,
		HealthCheckPeriod: time.Minute, StatementTimeout: 30 * time.Second,
	}
}

func trimSlash(p string) string {
	if len(p) > 0 && p[0] == '/' {
		return p[1:]
	}
	return p
}

func dsn(c config.DatabaseConfig) string {
	s := fmt.Sprintf("host=%s port=%d dbname=%s user=%s sslmode=%s", c.Host, c.Port, c.Name, c.User, c.SSLMode)
	if c.Password != "" {
		s += " password=" + c.Password
	}
	return s
}

func cronjobsCfg() config.CronjobsConfig {
	return config.CronjobsConfig{
		WorkerHeartbeatTimeoutSeconds: 30,
		AgentPurgeAfterDays:           30,
		TeamPurgeAfterDays:            30,
		MemoryMaxPerUserAgent:         100,
		MemoryAgeDays:                 90,
		MemoryMinConfidence:           0.7,
		MemoryVectorDedupThreshold:    0.95,
		ShareLinkPurgeAfterDays:       7,
		A2ASessionGCAfterDays:         30,
		BatchSize:                     1000,
	}
}

// seedUserTeamAgent inserts the minimum parent rows (user/team/agent) so child
// tables with FKs accept inserts. Returns the agent_id. pgx's extended protocol
// rejects multi-statement Exec with bound params (42601), so each insert is a
// separate Exec.
func seedUserTeamAgent(t *testing.T, pool *pgxpool.Pool, userID, teamID, agentID string) {
	t.Helper()
	ctx := context.Background()
	stmts := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users (user_id) VALUES ($1) ON CONFLICT DO NOTHING", []any{userID}},
		{"INSERT INTO teams (team_id, name, created_by) VALUES ($1, 'Team', $2) ON CONFLICT DO NOTHING", []any{teamID, userID}},
		{"INSERT INTO agents (agent_id, name, team_id, created_by) VALUES ($1, 'agent', $2, $3) ON CONFLICT DO NOTHING", []any{agentID, teamID, userID}},
	}
	for _, s := range stmts {
		_, err := pool.Exec(ctx, s.sql, s.args...)
		require.NoError(t, err)
	}
}

// ============ worker_heartbeat_timeout ============

// Scenario: running run 心跳超时 → 重置 pending；interrupted 不动。
func TestIntegration_WorkerHeartbeatTimeout(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	// running + 心跳 60s 前 → 应重置。
	_, err := pool.Exec(ctx, `
		INSERT INTO runs (run_id, thread_id, assistant_id, source, input, status, worker_id, last_heartbeat_time)
		VALUES ('r1','th1','a1','api','[]'::jsonb,'running','w1', NOW() - INTERVAL '60 seconds'),
		       ('r2','th2','a1','api','[]'::jsonb,'interrupted','w1', NOW() - INTERVAL '60 seconds')`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "worker_heartbeat_timeout"))

	var r1Status, r2Status string
	require.NoError(t, pool.QueryRow(ctx, "SELECT status FROM runs WHERE run_id='r1'").Scan(&r1Status))
	require.NoError(t, pool.QueryRow(ctx, "SELECT status FROM runs WHERE run_id='r2'").Scan(&r2Status))
	require.Equal(t, "pending", r1Status, "stale running run should reset to pending")
	require.Equal(t, "interrupted", r2Status, "interrupted run should NOT reset")
}

// ============ agent_purge ============

// Scenario: 30 天前软删 Agent → 物理清理 + 级联（runs/run_events/memories 删）。
func TestIntegration_AgentPurge(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	// 软删 Agent 31 天前 + 关联 runs/run_events/memories。
	_, err := pool.Exec(ctx, `
		UPDATE agents SET deleted_at = NOW() - INTERVAL '31 days' WHERE agent_id='a1';
		INSERT INTO runs (run_id, thread_id, assistant_id, source, input, status)
		VALUES ('r1','th1','a1','api','[]'::jsonb,'success');
		INSERT INTO run_events (run_id, thread_id, event_type, payload, seq)
		VALUES ('r1','th1','token','{}'::jsonb, 1);
		INSERT INTO agent_memories (uid, agent_id, memory_type, content, content_md5, confidence)
		VALUES ('u1','a1','fact','likes cats','x',0.9);
	`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "agent_purge"))

	var agentCount, runCount, eventCount, memCount int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agents WHERE agent_id='a1'").Scan(&agentCount))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE assistant_id='a1'").Scan(&runCount))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM run_events WHERE run_id='r1'").Scan(&eventCount))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agent_memories WHERE agent_id='a1'").Scan(&memCount))
	require.Equal(t, 0, agentCount, "agent should be physically deleted")
	require.Equal(t, 0, runCount, "agent runs should be deleted")
	require.Equal(t, 0, eventCount, "agent run_events should be deleted")
	require.Equal(t, 0, memCount, "agent memories should be deleted")
}

// Scenario: 未软删的 Agent 不动。
func TestIntegration_AgentPurge_KeepsLiveAgent(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "agent_purge"))

	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agents WHERE agent_id='a1'").Scan(&count))
	require.Equal(t, 1, count, "live agent should NOT be purged")
}

// ============ team_purge ============

// Scenario: 30 天前软删 Team + 无 agents → 删；有 agents → 不删。
func TestIntegration_TeamPurge(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1") // a1 属于 t1（未软删）
	seedUserTeamAgent(t, pool, "u1", "t2", "a2")
	// t2 软删 31 天前 + 删掉它的 agent a2（让 t2 无 agent）。
	_, err := pool.Exec(ctx, `
		UPDATE teams SET deleted_at = NOW() - INTERVAL '31 days' WHERE team_id IN ('t1','t2');
		DELETE FROM agents WHERE agent_id='a2';
	`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "team_purge"))

	var t1Count, t2Count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM teams WHERE team_id='t1'").Scan(&t1Count))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM teams WHERE team_id='t2'").Scan(&t2Count))
	require.Equal(t, 1, t1Count, "t1 has live agent a1 → NOT purged")
	require.Equal(t, 0, t2Count, "t2 has no agents → purged")
}

// ============ memory_retention ============

// Scenario: 200 条 fact → 100 上限 → 删 100；低 confidence + 老 → 删；expires_at 过期 → 删。
func TestIntegration_MemoryRetention(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	// 150 条 fact（>100 上限，删 50）。
	for i := 0; i < 150; i++ {
		_, err := pool.Exec(ctx, `
			INSERT INTO agent_memories (uid, agent_id, memory_type, content, content_md5, confidence)
			VALUES ('u1','a1','fact', $1, $2, 0.5)`,
			fmt.Sprintf("fact-%d", i), fmt.Sprintf("md5-%d", i))
		require.NoError(t, err)
	}
	// 1 条低 confidence + 100 天前创建 → 时效删。
	_, err := pool.Exec(ctx, `
		INSERT INTO agent_memories (uid, agent_id, memory_type, content, content_md5, confidence, created_at, last_accessed_at)
		VALUES ('u1','a1','fact','old','md5-old',0.3, NOW() - INTERVAL '100 days', NOW() - INTERVAL '100 days')`)
	require.NoError(t, err)
	// 1 条 expires_at 过期 → 显式删。
	_, err = pool.Exec(ctx, `
		INSERT INTO agent_memories (uid, agent_id, memory_type, content, content_md5, confidence, expires_at)
		VALUES ('u1','a1','fact','exp','md5-exp',0.9, NOW() - INTERVAL '1 day')`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "memory_retention"))

	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agent_memories WHERE agent_id='a1'").Scan(&count))
	// 152 inserted: 150 facts (conf 0.5) + 1 aged fact (conf 0.3, 100d) + 1 expired
	// fact (conf 0.9, expires_at past).
	// count cap keeps top-100 by confidence: the 0.9 + 99 of the 0.5 = 100 kept,
	// 52 deleted (51 of the 0.5 + the 0.3 aged one, which ranks last).
	// age step: the 0.3 fact was already deleted by count cap → 0 here.
	// explicit step: the 0.9 fact (kept by count cap) has expires_at past → deleted.
	// Net: 100 kept by count cap − 1 deleted by explicit = 99 remain.
	require.Equal(t, 99, count, "count cap keeps 100, explicit expiry then removes 1 → 99")
}

// ============ memory_vector_dedup ============

// Scenario: 两相似 fact → 删低 confidence；不相似不动。
func TestIntegration_MemoryVectorDedup(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	// embedding is VECTOR(1536) (schema-locked). Build two identical 1536-dim
	// vectors (similarity=1.0 > 0.95) + one orthogonal (similarity=0).
	v1 := vec1536(0) // [1,0,0,...]
	v2 := vec1536(1) // [0,1,0,...]
	_, err := pool.Exec(ctx, `
		INSERT INTO agent_memories (uid, agent_id, memory_type, content, content_md5, confidence, embedding)
		VALUES
		  ('u1','a1','fact','dup-hi','md5-hi',0.9, $1::vector),
		  ('u1','a1','fact','dup-lo','md5-lo',0.5, $1::vector),
		  ('u1','a1','fact','unique','md5-u', 0.5, $2::vector)
	`, v1, v2)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "memory_vector_dedup"))

	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agent_memories WHERE agent_id='a1'").Scan(&count))
	require.Equal(t, 2, count, "one of the duplicate pair deleted, unique kept → 2 remain")

	var loExists int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM agent_memories WHERE content_md5='md5-lo'").Scan(&loExists))
	require.Equal(t, 0, loExists, "lower-confidence duplicate should be deleted")
}

// vec1536 returns a 1536-dim vector string with a 1 at position idx and 0
// elsewhere, matching the schema's VECTOR(1536) column.
func vec1536(idx int) string {
	b := make([]byte, 0, 1536*2+2)
	b = append(b, '[')
	for i := 0; i < 1536; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		if i == idx {
			b = append(b, '1')
		} else {
			b = append(b, '0')
		}
	}
	b = append(b, ']')
	return string(b)
}

// ============ eval_share_cleanup ============

// Scenario: 过期 7 天的删；过期不足 7 天不删。
func TestIntegration_EvalShareCleanup(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")
	// eval_share_links → eval_runs → eval_scenarios → agents (FK chain).
	// eval_templates has no FK here (scenario.template_id is nullable).
	_, err := pool.Exec(ctx, `
		INSERT INTO eval_scenarios (scenario_id, agent_id, name, steps_json, created_by)
		VALUES ('scn','a1','S','[]'::jsonb,'u1');
		INSERT INTO eval_runs (eval_run_id, scenario_id, agent_id, snapshot_config, status, created_by)
		VALUES ('er1','scn','a1','{}'::jsonb,'completed','u1');
		INSERT INTO eval_share_links (share_token, eval_run_id, created_by, expires_at)
		VALUES
		  ('tok-old','er1','u1', NOW() - INTERVAL '10 days'),
		  ('tok-recent','er1','u1', NOW() - INTERVAL '3 days');
	`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "eval_share_cleanup"))

	var oldCount, recentCount int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM eval_share_links WHERE share_token='tok-old'").Scan(&oldCount))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM eval_share_links WHERE share_token='tok-recent'").Scan(&recentCount))
	require.Equal(t, 0, oldCount, "link expired >7 days should be purged")
	require.Equal(t, 1, recentCount, "link expired <7 days should be kept")
}

// ============ a2a_session_gc ============

// Scenario: 30 天未更新 a2a session → 删 checkpoints；runs 保留；非 a2a 不动。
func TestIntegration_A2ASessionGC(t *testing.T) {
	store, pool := newCronjobsDB(t)
	ctx := context.Background()
	seedUserTeamAgent(t, pool, "u1", "t1", "a1")

	// a2a run 31 天前更新 + checkpoint；非 a2a run 31 天前 + checkpoint。
	_, err := pool.Exec(ctx, `
		INSERT INTO runs (run_id, thread_id, assistant_id, source, input, status, a2a_session_id, updated_at)
		VALUES
		  ('r1','a2a-session-1','a1','a2a','[]'::jsonb,'success','a2a-session-1', NOW() - INTERVAL '31 days'),
		  ('r2','normal-thread','a1','api','[]'::jsonb,'success', NULL, NOW() - INTERVAL '31 days');
		INSERT INTO checkpoints (id, data) VALUES
		  ('a2a-session-1', '\x00'::bytea),
		  ('normal-thread', '\x00'::bytea);
	`)
	require.NoError(t, err)

	reg := prometheus.NewRegistry()
	m := cronjobs.NewMetrics(reg)
	r := cronjobs.NewRunner(pool, cronjobsCfg(), m)
	r.SetStore(store)
	require.NoError(t, r.Run(ctx, "a2a_session_gc"))

	var a2aCp, normalCp, runCount int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM checkpoints WHERE id='a2a-session-1'").Scan(&a2aCp))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM checkpoints WHERE id='normal-thread'").Scan(&normalCp))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE thread_id IN ('a2a-session-1','normal-thread')").Scan(&runCount))
	require.Equal(t, 0, a2aCp, "stale a2a session checkpoint should be cleared")
	require.Equal(t, 1, normalCp, "non-a2a checkpoint should NOT be cleared")
	require.Equal(t, 2, runCount, "runs rows should be kept (audit)")
}

// ============ Advisory Lock 互斥 ============

// Scenario: 两 goroutine 同 lockID → 恰一 ran=true 一 ran=false（真 PG advisory lock）。
func TestIntegration_AdvisoryLockMutualExclusion(t *testing.T) {
	_, pool := newCronjobsDB(t)
	ctx := context.Background()

	var ranTrue, ranFalse int64
	var mu sync.Mutex
	var wg sync.WaitGroup
	barrier := make(chan struct{})
	started := make(chan struct{}, 1)

	fn := func() {
		defer wg.Done()
		ran, _ := cronjobs.WithAdvisoryLock(ctx, pool, cronjobs.LockMemoryRetention, func(ctx context.Context) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-barrier
			return nil
		})
		mu.Lock()
		if ran {
			ranTrue++
		} else {
			ranFalse++
		}
		mu.Unlock()
	}

	wg.Add(2)
	go fn()
	<-started // 第一个拿到锁
	go fn()   // 第二个 TryLock 必失败
	time.Sleep(100 * time.Millisecond)
	close(barrier)
	wg.Wait()

	require.Equal(t, int64(1), ranTrue, "exactly one goroutine should acquire the lock")
	require.Equal(t, int64(1), ranFalse, "exactly one goroutine should be skipped")
}
