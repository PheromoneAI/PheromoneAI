//go:build integration

package pg_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
)

// seedRBACData inserts a team, members, and an agent for RBAC matrix tests.
// It uses raw SQL (no sqlc queries for writes yet) so the test is independent
// of the handler-layer store.
func seedRBACData(t *testing.T, c *pg.Client) {
	t.Helper()
	ctx := context.Background()
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES
			('u_owner'),('u_admin'),('u_member'),('u_writer'),('u_reader'),('u_outsider')
		ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES
			('t1','Team1','u_owner')
		ON CONFLICT DO NOTHING;
		INSERT INTO team_members (team_id, user_id, role) VALUES
			('t1','u_owner','owner'),
			('t1','u_admin','admin'),
			('t1','u_member','member'),
			('t1','u_writer','member'),
			('t1','u_reader','member')
		ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES
			('agent_a','rewriter','t1','u_owner')
		ON CONFLICT DO NOTHING;
		INSERT INTO agent_members (agent_id, user_id, role) VALUES
			('agent_a','u_writer','write'),
			('agent_a','u_reader','read')
		ON CONFLICT DO NOTHING;
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func newRBACStore(t *testing.T) (*pg.RBACStore, *pg.Client) {
	t.Helper()
	c := newMigratedClient(t)
	seedRBACData(t, c)
	return pg.NewRBACStore(c.Pool), c
}

func TestRBACStore_TeamMemberRole(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	role, err := store.GetTeamMemberRole(ctx, "t1", "u_owner")
	if err != nil || role != rbac.TeamRoleOwner {
		t.Errorf("owner role = %q err=%v, want owner", role, err)
	}
	// non-member → ErrNotFound
	if _, err := store.GetTeamMemberRole(ctx, "t1", "u_outsider"); err != rbac.ErrNotFound {
		t.Errorf("outsider: expected ErrNotFound, got %v", err)
	}
}

func TestRBACStore_IsTeamOwner(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	owner, err := store.IsTeamOwner(ctx, "t1", "u_owner")
	if err != nil || !owner {
		t.Errorf("u_owner should be owner, got owner=%v err=%v", owner, err)
	}
	nonOwner, err := store.IsTeamOwner(ctx, "t1", "u_admin")
	if err != nil || nonOwner {
		t.Errorf("u_admin should not be owner, got %v", nonOwner)
	}
}

func TestRBACStore_AgentMemberRole(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	role, err := store.GetAgentMemberRole(ctx, "agent_a", "u_writer")
	if err != nil || role != rbac.AgentRoleWrite {
		t.Errorf("writer role = %q err=%v, want write", role, err)
	}
	if _, err := store.GetAgentMemberRole(ctx, "agent_a", "u_outsider"); err != rbac.ErrNotFound {
		t.Errorf("outsider agent role: expected ErrNotFound, got %v", err)
	}
}

func TestRBACStore_GetAgentTeamID(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	teamID, err := store.GetAgentTeamID(ctx, "agent_a")
	if err != nil || teamID != "t1" {
		t.Errorf("team_id = %q err=%v, want t1", teamID, err)
	}
	if _, err := store.GetAgentTeamID(ctx, "agent_ghost"); err != rbac.ErrNotFound {
		t.Errorf("ghost agent: expected ErrNotFound, got %v", err)
	}
}

func TestRBACStore_ResolveAgentByID(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	res, err := store.ResolveAgent(ctx, rbac.ResolveAgentParams{AgentID: "agent_a"})
	if err != nil || res.TeamID != "t1" {
		t.Errorf("resolve by id: %+v err=%v", res, err)
	}
}

func TestRBACStore_ResolveAgentByNameInTeam(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	res, err := store.ResolveAgent(ctx, rbac.ResolveAgentParams{Name: "rewriter", TeamID: "t1"})
	if err != nil || res.AgentID != "agent_a" {
		t.Errorf("resolve by name in team: %+v err=%v", res, err)
	}
}

func TestRBACStore_ResolveAgentByNameAmbiguous(t *testing.T) {
	c := newMigratedClient(t)
	ctx := context.Background()
	// seed two teams with the same agent name
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u_o'),('u_o2') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','T1','u_o'),('t2','T2','u_o2') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES
			('agent_a','dup','t1','u_o'),('agent_b','dup','t2','u_o2') ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	store := pg.NewRBACStore(c.Pool)

	// no team context → ambiguous
	if _, err := store.ResolveAgent(ctx, rbac.ResolveAgentParams{Name: "dup"}); err != rbac.ErrAmbiguous {
		t.Errorf("expected ErrAmbiguous, got %v", err)
	}
	// with team context → resolves
	res, err := store.ResolveAgent(ctx, rbac.ResolveAgentParams{Name: "dup", TeamID: "t1"})
	if err != nil || res.AgentID != "agent_a" {
		t.Errorf("resolve dup in t1: %+v err=%v", res, err)
	}
}

func TestRBACStore_ResolveAgentNotFound(t *testing.T) {
	store, _ := newRBACStore(t)
	ctx := context.Background()

	if _, err := store.ResolveAgent(ctx, rbac.ResolveAgentParams{Name: "ghost"}); err != rbac.ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

// Scenario: 端到端 RBAC 决策矩阵 — 用 RBAC 中间件 + 真 RBACStore 跑完整决策树。
func TestRBAC_MiddlewareMatrixWithRealStore(t *testing.T) {
	store, _ := newRBACStore(t)
	r := rbac.New(store)

	// RequireAgentRole(AgentRoleWrite) on /api/agents/:agent_name; the JWT
	// middleware's context values are set by the inline Use below.
	matrix := []struct {
		name    string
		userID  string
		isAdmin bool
		want    int
	}{
		{"platform admin bypass", "u_x", true, 200},
		{"team owner bypass", "u_owner", false, 200},
		{"agent writer passes", "u_writer", false, 200},
		{"agent reader denied", "u_reader", false, 403},
		{"team member without agent role denied", "u_member", false, 403},
		{"outsider denied", "u_outsider", false, 403},
	}
	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			w := runRBACAgentRequest(r, tc.userID, tc.isAdmin)
			if w.Code != tc.want {
				t.Errorf("status = %d, want %d; body: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// runRBACAgentRequest simulates a JWT-authenticated GET /api/agents/rewriter
// through RequireAgentRole(AgentRoleWrite) and returns the recorder.
func runRBACAgentRequest(r *rbac.RBAC, userID string, isAdmin bool) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("is_platform_admin", isAdmin)
		c.Next()
	})
	engine.GET("/api/agents/:agent_name", r.RequireAgentRole(rbac.AgentRoleWrite), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/agents/rewriter", nil)
	engine.ServeHTTP(w, req)
	return w
}
