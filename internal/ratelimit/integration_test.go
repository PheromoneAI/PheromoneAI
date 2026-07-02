//go:build integration

package ratelimit_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// newEnv starts a PG + Redis container, migrates, and returns the pg client
// (for direct SQL seeding), the quota store, the redis counter, and the redis
// client.
func newEnv(t *testing.T) (*pg.Client, *pg.QuotaStore, *ratelimit.RedisCounter, *redisstore.Client) {
	t.Helper()
	ctx := context.Background()
	pgH := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgH.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, pgH.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}
	t.Cleanup(c.Close)

	// Seed a user + team (agent_quotas FK → agents → teams).
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES ('u_admin', FALSE) ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('team-1','Alpha','u_admin') ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Seed a published agent (agent_quotas.agent_id FK). model_name left NULL
	// (the fk_agents_model FK to team_models would otherwise require a row).
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO agents (agent_id, team_id, name, status, soul, visibility, created_by)
		VALUES ('agent-1','team-1','rewriter','published','be helpful','private','u_admin');
	`); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	store := pg.NewQuotaStore(c.Pool)
	counter := ratelimit.NewRedisCounter(rdb.Client)
	return c, store, counter, rdb
}

func dbConfig(t *testing.T, connStr string) pg.Config {
	t.Helper()
	u, err := url.Parse(connStr)
	if err != nil {
		t.Fatalf("parse %q: %v", connStr, err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return config.DatabaseConfig{
		Host: u.Hostname(), Port: port, Name: strings.TrimPrefix(u.Path, "/"),
		User: u.User.Username(), Password: pass, SSLMode: "disable",
		MaxConns: 5, MinConns: 1,
	}
}

func TestIntegration_QuotaStoreCRUD(t *testing.T) {
	_, store, _, _ := newEnv(t)
	ctx := context.Background()

	// No row → default (disabled).
	cfg, err := store.Get(ctx, "agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled {
		t.Error("default Enabled = true, want false")
	}

	// Upsert.
	if err := store.Upsert(ctx, ratelimit.QuotaConfig{
		AgentID:           "agent-1",
		Enabled:           true,
		RPMLimit:          60,
		TotalTokensLimit:  100000,
		TotalTokensWindow: ratelimit.WindowMonth,
		PerUserDailyLimit: 1000,
		UpdatedBy:         "u_admin",
	}); err != nil {
		t.Fatal(err)
	}

	cfg, err = store.Get(ctx, "agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.RPMLimit != 60 || cfg.TotalTokensLimit != 100000 || cfg.PerUserDailyLimit != 1000 {
		t.Errorf("after upsert cfg = %+v", cfg)
	}
	if cfg.TotalTokensWindow != ratelimit.WindowMonth {
		t.Errorf("window = %q, want month", cfg.TotalTokensWindow)
	}

	// Delete → back to default.
	if err := store.Delete(ctx, "agent-1"); err != nil {
		t.Fatal(err)
	}
	cfg, err = store.Get(ctx, "agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled {
		t.Error("after delete Enabled = true, want false (default)")
	}
}

func TestIntegration_QuotaHistoryExcludesSandboxEval(t *testing.T) {
	c, store, _, _ := newEnv(t)
	ctx := context.Background()

	// Seed runs across 2 days, mixing normal + sandbox + eval.
	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1)
	seed := func(label, source string, createdAt time.Time, total int32, meta string) {
		t.Helper()
		_, err := c.Pool.Exec(ctx, `
			INSERT INTO runs (run_id, thread_id, assistant_id, source, status, input, metadata_json, total_tokens, created_at)
			VALUES ($1,'t','agent-1',$2,'success','[]'::jsonb, $3::jsonb, $4, $5)`,
			"run-"+label, source, meta, total, createdAt)
		if err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}
	seed("n1", "api", now, 100, `{"source":"api"}`)
	seed("sb", "sandbox", now, 999, `{"sandbox":true,"source":"sandbox"}`)
	seed("n2", "api", yesterday, 50, `{"source":"api"}`)
	seed("ev", "eval", yesterday, 888, `{"eval":true,"source":"eval"}`)

	points, err := store.QuotaHistory(ctx, "agent-1", 7)
	if err != nil {
		t.Fatal(err)
	}
	var totalReq, totalTokens int64
	for _, p := range points {
		totalReq += p.Requests
		totalTokens += p.Tokens
	}
	// 2 normal runs (today 100 + yesterday 50) → 2 requests, 150 tokens.
	// sandbox (999) + eval (888) excluded.
	if totalReq != 2 {
		t.Errorf("total requests = %d, want 2 (sandbox/eval excluded); points=%+v", totalReq, points)
	}
	if totalTokens != 150 {
		t.Errorf("total tokens = %d, want 150", totalTokens)
	}
}

func TestIntegration_RedisCounterRealRedis(t *testing.T) {
	_, _, counter, _ := newEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC)

	// RPM INCR.
	cnt, err := counter.IncrRPM(ctx, "agent-1", now)
	if err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Errorf("rpm = %d, want 1", cnt)
	}

	// Tokens INCR + read back.
	if _, err := counter.IncrTokens(ctx, "agent-1", ratelimit.WindowMonth, 1000, now); err != nil {
		t.Fatal(err)
	}
	got, err := counter.TokensCurrent(ctx, "agent-1", ratelimit.WindowMonth)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1000 {
		t.Errorf("tokens = %d, want 1000", got)
	}

	// Per-user daily + TopCallers.
	if _, err := counter.IncrUserDaily(ctx, "agent-1", "token:abc", now); err != nil {
		t.Fatal(err)
	}
	if _, err := counter.IncrUserDaily(ctx, "agent-1", "token:abc", now); err != nil {
		t.Fatal(err)
	}
	if _, err := counter.IncrUserDaily(ctx, "agent-1", "user:u1", now); err != nil {
		t.Fatal(err)
	}
	callers, err := counter.TopCallers(ctx, "agent-1", now, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(callers) != 2 {
		t.Fatalf("callers = %d, want 2: %+v", len(callers), callers)
	}
	if callers[0].Caller != "token:abc" || callers[0].Count != 2 {
		t.Errorf("top caller = %+v, want token:abc/2", callers[0])
	}
}

// TestIntegration_MiddlewareRPMBreach exercises the full middleware stack against
// real PG (quota config) + Redis (counters): a configured RPM limit, breached on
// the 3rd request, returns 429 with the rpm_exceeded body + Retry-After header.
func TestIntegration_MiddlewareRPMBreach(t *testing.T) {
	_, store, counter, _ := newEnv(t)
	ctx := context.Background()
	if err := store.Upsert(ctx, ratelimit.QuotaConfig{
		AgentID: "agent-1", Enabled: true, RPMLimit: 2, PerUserDailyLimit: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	cache := ratelimit.NewQuotaCache(store)
	mw := ratelimit.QuotaMiddleware(ratelimit.MiddlewareDeps{
		Store: cache, Counter: counter, Config: ratelimit.DefaultConfig(),
		NowFunc: func() time.Time { return time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC) },
	})

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.POST("/api/v1/agents/:id/runs/stream", setBearer("tok-1"), mw, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// 2 requests pass (RPM limit 2), 3rd breaches.
	for i := 0; i < 2; i++ {
		w := doIntReq(r, "agent-1")
		if w.Code != http.StatusOK {
			t.Errorf("req %d: status = %d, want 200", i, w.Code)
		}
	}
	w := doIntReq(r, "agent-1")
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("3rd req status = %d, want 429; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "rpm_exceeded") {
		t.Errorf("body = %s, want rpm_exceeded", w.Body.String())
	}
}

// TestIntegration_MiddlewareTokenPreallocatedPropagates verifies the middleware
// sets CtxTokenPreallocated and the Redis token counter was INCR'd by the
// estimate (end-to-end PG + Redis).
func TestIntegration_MiddlewareTokenPreallocatedPropagates(t *testing.T) {
	_, store, counter, _ := newEnv(t)
	ctx := context.Background()
	if err := store.Upsert(ctx, ratelimit.QuotaConfig{
		AgentID: "agent-1", Enabled: true, TotalTokensLimit: 100000, TotalTokensWindow: ratelimit.WindowMonth,
	}); err != nil {
		t.Fatal(err)
	}
	cache := ratelimit.NewQuotaCache(store)
	mw := ratelimit.QuotaMiddleware(ratelimit.MiddlewareDeps{
		Store: cache, Counter: counter, Config: ratelimit.DefaultConfig(),
		NowFunc: func() time.Time { return time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC) },
	})
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	var gotPre int64
	var hasPre bool
	r.POST("/api/v1/agents/:id/runs/stream", setBearer("tok-1"), mw, func(c *gin.Context) {
		v, ok := c.Get(ratelimit.CtxTokenPreallocated)
		gotPre, hasPre = v.(int64), ok
		c.Status(http.StatusOK)
	})
	w := doIntReq(r, "agent-1")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if !hasPre {
		t.Fatal("CtxTokenPreallocated not set (would not propagate to runs.metadata)")
	}
	if gotPre < 500 {
		t.Errorf("preallocated = %d, want >= 500 (clamped min)", gotPre)
	}
	// And the Redis token counter was INCR'd by the estimate.
	got, err := counter.TokensCurrent(ctx, "agent-1", ratelimit.WindowMonth)
	if err != nil {
		t.Fatal(err)
	}
	if got != gotPre {
		t.Errorf("redis tokens = %d, want %d (the pre-allocation)", got, gotPre)
	}
}

func setBearer(tokenID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(credentials.CtxAPITokenID, tokenID)
		c.Set(credentials.CtxAgentID, "agent-1")
		c.Next()
	}
}

func doIntReq(r http.Handler, agentID string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/stream", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
