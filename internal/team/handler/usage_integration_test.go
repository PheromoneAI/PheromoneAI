//go:build integration

package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/internal/team"
	teamhandler "github.com/PheromoneAI/pheromoneai/internal/team/handler"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newUsageEnv provisions a migrated PG + Redis container, seeds users, and
// wires a real Team handler with the TeamUsageStore (pg.QuotaStore) + a real
// RedisCounter so GET /api/teams/:tid/usage exercises the full aggregation
// path. nowFunc is pinned so the RPM key is deterministic.
func newUsageEnv(t *testing.T) (*pg.Client, *teamhandler.Handler, *rbac.RBAC, *ratelimit.RedisCounter) {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, h.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)

	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES
			('u_owner', FALSE),
			('u_member', FALSE),
			('u_outsider', FALSE)
		ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed users: %v", err)
	}

	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	userStore := pg.NewUserStore(c.Pool)
	teamStore := pg.NewTeamStore(c.Pool, userStore)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	counter := ratelimit.NewRedisCounter(rdb.Client)
	// Pin the clock so the RPM counter key (minute-scoped) is stable across the
	// IncrRPM + GetTeamUsage calls within a test.
	pinned := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	handler := teamhandler.NewHandler(teamStore, r, teamhandler.HandlerConfig{
		UsageStore: pg.NewQuotaStore(c.Pool),
		Counter:    counter,
		NowFunc:    func() time.Time { return pinned },
	})
	return c, handler, r, counter
}

// usageRouter builds an engine that injects the caller's identity, then
// registers the team routes (including /usage, since usageStore is wired).
func usageRouter(h *teamhandler.Handler, userID string, isAdmin bool) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, userID)
		c.Set(middleware.CtxIsAdmin, isAdmin)
		c.Next()
	})
	h.Register(g)
	return r
}

// seedTeamWithAgents creates a team owned by u_owner, then inserts two active
// agents under it with the given names. Returns the team_id.
func seedTeamWithAgents(t *testing.T, c *pg.Client) string {
	t.Helper()
	ctx := context.Background()
	ownerRouter := usageRouter(newUsageHandlerForSeed(t, c), "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams", `{"name":"UsageTeam"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create team status = %d; body=%s", w.Code, w.Body.String())
	}
	var created team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO agents (agent_id, name, team_id, created_by, status) VALUES
			('agent_a', 'Alpha', $1, 'u_owner', 'published'),
			('agent_b', 'Beta',  $1, 'u_owner', 'published');
	`, created.TeamID); err != nil {
		t.Fatalf("seed agents: %v", err)
	}
	return created.TeamID
}

// newUsageHandlerForSeed builds a handler solely for creating a team during seed
// (no usage store needed for the POST /api/teams path).
func newUsageHandlerForSeed(t *testing.T, c *pg.Client) *teamhandler.Handler {
	t.Helper()
	userStore := pg.NewUserStore(c.Pool)
	teamStore := pg.NewTeamStore(c.Pool, userStore)
	rbacStore := pg.NewRBACStore(c.Pool)
	return teamhandler.NewHandler(teamStore, rbac.New(rbacStore), teamhandler.HandlerConfig{})
}

// seedRuns inserts runs for the given agents with explicit total_tokens. The
// rows are created with created_at = NOW() so they fall inside the 30-day
// window. metadata_json omits sandbox/eval so the aggregation includes them.
// Each row is {agentID, status, totalTokens}.
func seedRuns(t *testing.T, c *pg.Client, rows [][3]any) {
	t.Helper()
	ctx := context.Background()
	for i, r := range rows {
		agentID, status, tokens := r[0].(string), r[1].(string), r[2].(int)
		runID := "run-" + agentID + "-" + status + "-" + strings.Repeat("x", i+1)
		if _, err := c.Pool.Exec(ctx, `
			INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status, total_tokens)
			VALUES ($1, 't', $2, 'api', '[]'::jsonb, '{}'::jsonb, $3, $4);
		`, runID, agentID, status, tokens); err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}
}

// Scenario: 成功返回用量聚合 — team 下 2 个 agent，runs 聚合 + 排序 + 趋势 + rpm。
func TestTeamUsage_Aggregation(t *testing.T) {
	c, h, _, counter := newUsageEnv(t)
	tid := seedTeamWithAgents(t, c)

	// agent_a: 2 calls, 30 tokens; agent_b: 1 call, 100 tokens. agent_b has the
	// higher token sum but fewer calls — agents must sort by calls desc, so
	// agent_a ranks first.
	seedRuns(t, c, [][3]any{
		{"agent_a", "success", 10},
		{"agent_a", "success", 20},
		{"agent_b", "success", 100},
	})

	// Seed a quota row for agent_a so quota_limit is non-zero (rpm_limit).
	ctx := context.Background()
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO agent_quotas (agent_id, rpm_limit, enabled, total_tokens_window, created_at, updated_at)
		VALUES ('agent_a', 60, TRUE, 'month', NOW(), NOW());
	`); err != nil {
		t.Fatalf("seed quota: %v", err)
	}

	// Bump the current-minute RPM counter for agent_a so rpm_current > 0.
	pinned := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	if _, err := counter.IncrRPM(ctx, "agent_a", pinned); err != nil {
		t.Fatalf("incr rpm: %v", err)
	}

	ownerRouter := usageRouter(h, "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodGet, "/api/teams/"+tid+"/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("usage status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		TotalCalls  int64 `json:"total_calls"`
		TotalTokens int64 `json:"total_tokens"`
		WindowDays  int   `json:"window_days"`
		Agents      []struct {
			AgentID     string `json:"agent_id"`
			Name        string `json:"name"`
			Calls       int64  `json:"calls"`
			TotalTokens int64  `json:"total_tokens"`
			RPMCurrent  int64  `json:"rpm_current"`
			QuotaLimit  int64  `json:"quota_limit"`
		} `json:"agents"`
		Trend []struct {
			Date        string `json:"date"`
			Calls       int64  `json:"calls"`
			TotalTokens int64  `json:"total_tokens"`
		} `json:"trend"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v; body=%s", err, w.Body.String())
	}

	if resp.TotalCalls != 3 {
		t.Errorf("total_calls = %d, want 3", resp.TotalCalls)
	}
	if resp.TotalTokens != 130 {
		t.Errorf("total_tokens = %d, want 130", resp.TotalTokens)
	}
	if resp.WindowDays != 30 {
		t.Errorf("window_days = %d, want 30", resp.WindowDays)
	}
	if len(resp.Agents) != 2 {
		t.Fatalf("agents = %d, want 2", len(resp.Agents))
	}
	// Sorted by calls desc: agent_a (2) before agent_b (1).
	if resp.Agents[0].AgentID != "agent_a" || resp.Agents[1].AgentID != "agent_b" {
		t.Errorf("agent order = %s,%s; want agent_a,agent_b (by calls desc)",
			resp.Agents[0].AgentID, resp.Agents[1].AgentID)
	}
	if resp.Agents[0].Calls != 2 || resp.Agents[0].TotalTokens != 30 {
		t.Errorf("agent_a stats = {calls:%d, tokens:%d}; want {2, 30}",
			resp.Agents[0].Calls, resp.Agents[0].TotalTokens)
	}
	if resp.Agents[0].QuotaLimit != 60 {
		t.Errorf("agent_a quota_limit = %d, want 60", resp.Agents[0].QuotaLimit)
	}
	if resp.Agents[1].QuotaLimit != 0 {
		t.Errorf("agent_b quota_limit = %d, want 0 (no row)", resp.Agents[1].QuotaLimit)
	}
	if resp.Agents[0].RPMCurrent != 1 {
		t.Errorf("agent_a rpm_current = %d, want 1", resp.Agents[0].RPMCurrent)
	}
	if resp.Agents[1].RPMCurrent != 0 {
		t.Errorf("agent_b rpm_current = %d, want 0", resp.Agents[1].RPMCurrent)
	}
	// Trend: all three runs are on the same UTC day (pinned/seeded NOW()).
	if len(resp.Trend) != 1 {
		t.Fatalf("trend points = %d, want 1 (same day)", len(resp.Trend))
	}
	if resp.Trend[0].Calls != 3 || resp.Trend[0].TotalTokens != 130 {
		t.Errorf("trend[0] = {calls:%d, tokens:%d}; want {3, 130}",
			resp.Trend[0].Calls, resp.Trend[0].TotalTokens)
	}
}

// Scenario: 空 Team 返回空结构 — team 无 active agent → 200 + zero totals.
func TestTeamUsage_EmptyTeam(t *testing.T) {
	c, h, _, _ := newUsageEnv(t)
	ctx := context.Background()

	// Create a team with no agents.
	ownerRouter := usageRouter(h, "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams", `{"name":"EmptyTeam"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create team status = %d; body=%s", w.Code, w.Body.String())
	}
	var created team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Sanity: no agents under the team.
	var n int64
	if err := c.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM agents WHERE team_id = $1`, created.TeamID).Scan(&n); err != nil {
		t.Fatalf("count agents: %v", err)
	}
	if n != 0 {
		t.Fatalf("expected 0 agents, got %d", n)
	}

	w = reqJSON(t, ownerRouter, http.MethodGet, "/api/teams/"+created.TeamID+"/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("usage status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp usageResponseShape
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.TotalCalls != 0 || resp.TotalTokens != 0 || len(resp.Agents) != 0 || len(resp.Trend) != 0 {
		t.Errorf("empty team resp = %+v; want zero totals + empty slices", resp)
	}
}

// Scenario: 权限不足 — a non-member GETs usage → 403 team_role_denied.
func TestTeamUsage_ForbiddenForNonMember(t *testing.T) {
	c, h, _, _ := newUsageEnv(t)
	tid := seedTeamWithAgents(t, c)

	// u_outsider is not a member of the team.
	outsiderRouter := usageRouter(h, "u_outsider", false)
	w := reqJSON(t, outsiderRouter, http.MethodGet, "/api/teams/"+tid+"/usage", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("usage status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Error != "team_role_denied" {
		t.Errorf("error code = %q, want team_role_denied; body=%s", body.Error, w.Body.String())
	}
}

// Scenario: member 可看 — a regular member (not owner/admin) GETs usage → 200.
func TestTeamUsage_MemberCanRead(t *testing.T) {
	c, h, _, _ := newUsageEnv(t)
	tid := seedTeamWithAgents(t, c)

	// Owner adds u_member as a plain member.
	ownerRouter := usageRouter(h, "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams/"+tid+"/members",
		`{"user_id":"u_member","role":"member"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add member status = %d; body=%s", w.Code, w.Body.String())
	}

	memberRouter := usageRouter(h, "u_member", false)
	w = reqJSON(t, memberRouter, http.MethodGet, "/api/teams/"+tid+"/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("member usage status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

// usageResponseShape is the minimal shape for empty-team assertions.
type usageResponseShape struct {
	TotalCalls  int64 `json:"total_calls"`
	TotalTokens int64 `json:"total_tokens"`
	Agents      []any `json:"agents"`
	Trend       []any `json:"trend"`
}
