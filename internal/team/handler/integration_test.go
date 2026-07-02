//go:build integration

package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/team"
	teamhandler "github.com/PheromoneAI/pheromoneai/internal/team/handler"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// newTeamEnv provisions a migrated PG container, seeds users, and wires a real
// Team handler (pg.TeamStore + pg.RBACStore + real rbac) behind a JWT-shim
// router. The returned router injects the given identity per request.
func newTeamEnv(t *testing.T) (*pg.Client, *teamhandler.Handler, *rbac.RBAC) {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, h.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)

	// Seed the platform admin + a few regular users.
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES
			('u_admin', TRUE),
			('u_owner', FALSE),
			('u_alice', FALSE),
			('u_bob', FALSE)
		ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed users: %v", err)
	}

	userStore := pg.NewUserStore(c.Pool)
	teamStore := pg.NewTeamStore(c.Pool, userStore)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	handler := teamhandler.NewHandler(teamStore, r, teamhandler.HandlerConfig{
		IDGen: func() (string, error) { return crypto.RandomBase62(6) },
	})
	return c, handler, r
}

// dbConfig parses a postgres:// URL into a config.DatabaseConfig so pg.Open
// exercises the same DSN-building path as prod. Mirrors the helper in the pg
// package's own tests.
func dbConfig(t *testing.T, connStr string) config.DatabaseConfig {
	t.Helper()
	u, err := url.Parse(connStr)
	if err != nil {
		t.Fatalf("parse %q: %v", connStr, err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return config.DatabaseConfig{
		Host:              u.Hostname(),
		Port:              port,
		Name:              strings.TrimPrefix(u.Path, "/"),
		User:              u.User.Username(),
		Password:          pass,
		SSLMode:           "disable",
		MaxConns:          5,
		MinConns:          1,
		MaxConnLifetime:   time.Hour,
		MaxConnIdleTime:   30 * time.Minute,
		HealthCheckPeriod: time.Minute,
		StatementTimeout:  30 * time.Second,
	}
}

// router builds an engine that injects the caller's identity, then registers
// the team routes.
func router(h *teamhandler.Handler, userID string, isAdmin bool) *gin.Engine {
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

func reqJSON(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var httpReq *http.Request
	if body != "" {
		httpReq = httptest.NewRequest(method, path, strings.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
	} else {
		httpReq = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httpReq)
	return w
}

// Scenario: 10.1 完整跑 create team → add member → patch role → list members
// → delete member.
func TestTeamIntegration_FullLifecycle(t *testing.T) {
	_, h, _ := newTeamEnv(t)
	ctx := context.Background()

	// u_owner creates a team.
	ownerRouter := router(h, "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams", `{"name":"Gamma","description":"g"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create team status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var created team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tid := created.TeamID
	if !strings.HasPrefix(tid, "team-") {
		t.Fatalf("team_id = %q, want team-* prefix", tid)
	}
	if created.Role != team.RoleOwner {
		t.Errorf("role = %q, want owner", created.Role)
	}

	// Add u_bob as member.
	w = reqJSON(t, ownerRouter, http.MethodPost, "/api/teams/"+tid+"/members", `{"user_id":"u_bob","role":"member"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add member status = %d, want 201; body=%s", w.Code, w.Body.String())
	}

	// u_bob can now reach a member-guarded endpoint (RBAC invalidate took
	// effect). Use /members — same RequireTeamRole(member+) guard as the
	// agent list, which is now owned by the agent handler.
	bobRouter := router(h, "u_bob", false)
	w = reqJSON(t, bobRouter, http.MethodGet, "/api/teams/"+tid+"/members", "")
	if w.Code != http.StatusOK {
		t.Errorf("u_bob members status = %d, want 200 (invalidate worked)", w.Code)
	}

	// Patch u_bob to admin.
	w = reqJSON(t, ownerRouter, http.MethodPatch, "/api/teams/"+tid+"/members/u_bob", `{"role":"admin"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch role status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	// List members shows owner + admin.
	w = reqJSON(t, ownerRouter, http.MethodGet, "/api/teams/"+tid+"/members", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list members status = %d, want 200", w.Code)
	}
	var ml struct {
		Items []team.MemberResponse `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ml); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(ml.Items) != 2 {
		t.Errorf("members = %d, want 2", len(ml.Items))
	}

	// Delete u_bob → 204.
	w = reqJSON(t, ownerRouter, http.MethodDelete, "/api/teams/"+tid+"/members/u_bob", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete member status = %d, want 204", w.Code)
	}
	// u_bob is now denied again (invalidate after removal).
	w = reqJSON(t, bobRouter, http.MethodGet, "/api/teams/"+tid+"/members", "")
	if w.Code != http.StatusForbidden {
		t.Errorf("post-remove u_bob members status = %d, want 403", w.Code)
	}
	_ = ctx
}

// Scenario: 10.2 软删除后该 Team 不再出现在 GET /api/teams.
func TestTeamIntegration_SoftDeleteInvisible(t *testing.T) {
	_, h, _ := newTeamEnv(t)

	ownerRouter := router(h, "u_owner", false)
	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams", `{"name":"Delta"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created team.TeamResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Visible before delete.
	w = reqJSON(t, ownerRouter, http.MethodGet, "/api/teams", "")
	var before team.TeamListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &before)
	if len(before.Items) != 1 {
		t.Fatalf("before delete items = %d, want 1", len(before.Items))
	}

	// Delete (no agents → 204).
	w = reqJSON(t, ownerRouter, http.MethodDelete, "/api/teams/"+created.TeamID, "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body=%s", w.Code, w.Body.String())
	}

	// Invisible after delete.
	w = reqJSON(t, ownerRouter, http.MethodGet, "/api/teams", "")
	var after team.TeamListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &after)
	if len(after.Items) != 0 {
		t.Errorf("after delete items = %d, want 0", len(after.Items))
	}
}

// Scenario: 有未软删 Agent 时 DELETE → 409 team_has_agents (real DB agent row).
func TestTeamIntegration_DeleteWithAgents(t *testing.T) {
	c, h, _ := newTeamEnv(t)
	ctx := context.Background()
	ownerRouter := router(h, "u_owner", false)

	w := reqJSON(t, ownerRouter, http.MethodPost, "/api/teams", `{"name":"Epsilon"}`)
	var created team.TeamResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Insert a live agent directly (agent CRUD is Phase 5).
	if _, err := c.Pool.Exec(ctx,
		`INSERT INTO agents (agent_id, name, team_id, created_by, status) VALUES ('agent_x','x',$1,'u_owner','draft')`,
		created.TeamID,
	); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	w = reqJSON(t, ownerRouter, http.MethodDelete, "/api/teams/"+created.TeamID, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("delete status = %d, want 409", w.Code)
	}
	if !strings.Contains(w.Body.String(), "team_has_agents") {
		t.Errorf("body %q should contain team_has_agents", w.Body.String())
	}
}

// Scenario: platform admin lists all teams (cross-team, no membership filter).
func TestTeamIntegration_AdminListsAll(t *testing.T) {
	_, h, _ := newTeamEnv(t)
	// Two different owners create a team each.
	w := reqJSON(t, router(h, "u_owner", false), http.MethodPost, "/api/teams", `{"name":"Z1"}`)
	if w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body.String())
	}
	w = reqJSON(t, router(h, "u_alice", false), http.MethodPost, "/api/teams", `{"name":"Z2"}`)
	if w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body.String())
	}

	// u_owner's own list sees only Z1.
	w = reqJSON(t, router(h, "u_owner", false), http.MethodGet, "/api/teams", "")
	var mine team.TeamListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &mine)
	if len(mine.Items) != 1 {
		t.Errorf("u_owner teams = %d, want 1", len(mine.Items))
	}

	// Platform admin sees both.
	w = reqJSON(t, router(h, "u_admin", true), http.MethodGet, "/api/admin/teams", "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin list status = %d, want 200", w.Code)
	}
	var all team.TeamListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if all.Total < 2 {
		t.Errorf("admin total = %d, want >=2", all.Total)
	}
}
