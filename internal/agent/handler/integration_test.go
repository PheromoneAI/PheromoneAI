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
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	agenthandler "github.com/PheromoneAI/pheromoneai/internal/agent/handler"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// newAgentEnv provisions a migrated PG, seeds users + a team (with u_admin as
// owner), and wires a real Agent handler (pg.AgentStore + pg.RBACStore + real
// rbac) behind a JWT-shim router.
func newAgentEnv(t *testing.T) (*pg.Client, *agenthandler.Handler, *rbac.RBAC, string) {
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
			('u_admin', FALSE),
			('u_writer', FALSE)
		ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	// Create a team with u_admin as owner (so RequireTeamRole admits them and
	// RequireAgentRole's owner short-circuit applies).
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO teams (team_id, name, description, created_by) VALUES
			('team-1', 'Alpha', 'test team', 'u_admin');
		INSERT INTO team_members (team_id, user_id, role) VALUES
			('team-1', 'u_admin', 'owner'),
			('team-1', 'u_writer', 'member');
	`); err != nil {
		t.Fatalf("seed team: %v", err)
	}

	agentStore := pg.NewAgentStore(c.Pool)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	handler := agenthandler.NewHandler(agentStore, r, rbacStore, nil, nil, nil, agenthandler.HandlerConfig{
		IDGen: func() (string, error) { return crypto.RandomBase62(6) },
	})
	return c, handler, r, "team-1"
}

// agentRouter builds a gin engine injecting the caller's identity.
func agentRouter(h *agenthandler.Handler, userID string, isAdmin bool) *gin.Engine {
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

func agentDoJSON(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequestWithContext(context.Background(), method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// dbConfig parses a postgres:// URL into a config.DatabaseConfig so pg.Open
// exercises the same DSN-building path as prod. Mirrors the helper in the
// team/pg package tests (testcontainers maps a random port).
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

// TestAgentIntegration_CRUDLifecycle exercises the full create → list → get →
// patch → publish → disable → archive → restore → soft-delete path against a
// real PG (spec: 9.1 完整 CRUD + 状态机 / 软删 → restore 路径).
func TestAgentIntegration_CRUDLifecycle(t *testing.T) {
	_, h, _, _ := newAgentEnv(t)
	r := agentRouter(h, "u_admin", false)

	// create
	w := agentDoJSON(t, r, http.MethodPost, "/api/teams/team-1/agents", `{"name":"rewriter","soul":"be helpful"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body=%s", w.Code, w.Body.String())
	}
	var created agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Status != agent.StatusDraft {
		t.Fatalf("status = %q, want draft", created.Status)
	}

	// list sees it
	w = agentDoJSON(t, r, http.MethodGet, "/api/teams/team-1/agents", "")
	var list agent.AgentListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if list.Total != 1 {
		t.Fatalf("list total = %d, want 1", list.Total)
	}

	// get detail
	w = agentDoJSON(t, r, http.MethodGet, "/api/agents/rewriter", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get status = %d; body=%s", w.Code, w.Body.String())
	}

	// patch description
	w = agentDoJSON(t, r, http.MethodPatch, "/api/agents/rewriter", `{"description":"updated desc"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch status = %d; body=%s", w.Code, w.Body.String())
	}

	// publish (soul set) → published
	w = agentDoJSON(t, r, http.MethodPost, "/api/agents/rewriter/publish", "")
	if w.Code != http.StatusOK {
		t.Fatalf("publish status = %d; body=%s", w.Code, w.Body.String())
	}

	// disable → disabled
	w = agentDoJSON(t, r, http.MethodPost, "/api/agents/rewriter/disable", "")
	if w.Code != http.StatusOK {
		t.Fatalf("disable status = %d; body=%s", w.Code, w.Body.String())
	}

	// archive → archived
	w = agentDoJSON(t, r, http.MethodPost, "/api/agents/rewriter/archive", "")
	if w.Code != http.StatusOK {
		t.Fatalf("archive status = %d; body=%s", w.Code, w.Body.String())
	}

	// restore → draft
	w = agentDoJSON(t, r, http.MethodPost, "/api/agents/rewriter/restore", "")
	if w.Code != http.StatusOK {
		t.Fatalf("restore status = %d; body=%s", w.Code, w.Body.String())
	}
	var restored agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &restored)
	if restored.Status != agent.StatusDraft {
		t.Errorf("restored status = %q, want draft", restored.Status)
	}

	// soft delete → invisible
	w = agentDoJSON(t, r, http.MethodDelete, "/api/agents/rewriter", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d; body=%s", w.Code, w.Body.String())
	}
	w = agentDoJSON(t, r, http.MethodGet, "/api/agents/rewriter", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("get after delete = %d, want 404", w.Code)
	}
}

// TestAgentIntegration_DuplicateExportImport exercises the duplicate → export →
// import round trip against a real PG (spec: 9.1 / 8.3 / 8.4).
func TestAgentIntegration_DuplicateExportImport(t *testing.T) {
	_, h, _, _ := newAgentEnv(t)
	r := agentRouter(h, "u_admin", false)

	// create + publish a source agent
	agentDoJSON(t, r, http.MethodPost, "/api/teams/team-1/agents", `{"name":"src","soul":"be helpful"}`)
	agentDoJSON(t, r, http.MethodPost, "/api/agents/src/publish", "")

	// duplicate
	w := agentDoJSON(t, r, http.MethodPost, "/api/agents/src/duplicate", `{"new_name":"copy"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("duplicate status = %d; body=%s", w.Code, w.Body.String())
	}
	var dup agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &dup)
	if dup.Status != agent.StatusDraft {
		t.Errorf("dup status = %q, want draft", dup.Status)
	}

	// export the copy
	w = agentDoJSON(t, r, http.MethodGet, "/api/agents/copy/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export status = %d; body=%s", w.Code, w.Body.String())
	}
	exportBody := w.Body.String()

	// re-import under a new name
	var exp agent.AgentExport
	_ = json.Unmarshal([]byte(exportBody), &exp)
	exp.Name = "imported-2"
	body, _ := json.Marshal(exp)
	w = agentDoJSON(t, r, http.MethodPost, "/api/teams/team-1/agents/import", string(body))
	if w.Code != http.StatusCreated {
		t.Fatalf("import status = %d; body=%s", w.Code, w.Body.String())
	}
}

// recordingCreds is a CredentialsHook that records its calls (spec: 9.2 验证 hook
// 调用顺序). It returns a non-empty secret so the publish response carries
// display_once=true, proving the hook fired.
type recordingCreds struct {
	called []string
}

func (r *recordingCreds) OnFirstPublish(ctx context.Context, tx pgx.Tx, agentID string) (string, string, error) {
	r.called = append(r.called, agentID)
	return "sk-test", "bearer-test", nil
}

// TestAgentIntegration_PublishFiresCredsHook verifies the credentials hook is
// invoked on publish (spec: 9.2 模拟 Plugin / Model proposal 的 stub，验证 hook
// 调用顺序). The noop default never sets display_once; a real (recording) hook
// does, so this also proves the hook is wired.
func TestAgentIntegration_PublishFiresCredsHook(t *testing.T) {
	ctx := context.Background()
	hc := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, hc.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, hc.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES ('u_admin', FALSE) ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, description, created_by) VALUES ('team-1', 'Alpha', 't', 'u_admin');
		INSERT INTO team_members (team_id, user_id, role) VALUES ('team-1', 'u_admin', 'owner');
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	creds := &recordingCreds{}
	agentStore := pg.NewAgentStore(c.Pool)
	rbacStore := pg.NewRBACStore(c.Pool)
	rb := rbac.New(rbacStore)
	h := agenthandler.NewHandler(agentStore, rb, rbacStore, nil, nil, creds, agenthandler.HandlerConfig{
		IDGen: func() (string, error) { return crypto.RandomBase62(6) },
	})
	r := agentRouter(h, "u_admin", false)

	agentDoJSON(t, r, http.MethodPost, "/api/teams/team-1/agents", `{"name":"pub","soul":"be helpful"}`)
	w := agentDoJSON(t, r, http.MethodPost, "/api/agents/pub/publish", "")
	if w.Code != http.StatusOK {
		t.Fatalf("publish status = %d; body=%s", w.Code, w.Body.String())
	}
	if len(creds.called) != 1 {
		t.Fatalf("creds hook called %d times, want 1", len(creds.called))
	}
	var resp agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.DisplayOnce {
		t.Error("display_once = false, want true (creds hook should populate secrets)")
	}
	if resp.SecretKey != "sk-test" {
		t.Errorf("secret_key = %q, want sk-test", resp.SecretKey)
	}
}

// Scenario (§4.4): GET /api/agents/:name 回显已绑定的 skills/mcp_servers。
func TestAgentIntegration_EchoBoundRefs(t *testing.T) {
	c, h, _, _ := newAgentEnv(t)
	ctx := context.Background()

	// Create an agent.
	r := agentRouter(h, "u_admin", false)
	w := agentDoJSON(t, r, http.MethodPost, "/api/teams/team-1/agents", `{"name":"binder","soul":"x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}

	// Bind a published skill + a published MCP server directly via the stores.
	pluginStore := pg.NewPluginStore(c.Pool)
	if _, err := pluginStore.CreateSkill(ctx, plugin.CreateSkillParams{
		SkillID: "skl-echo", Name: "echo-skill", Version: "2.1.0",
		SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://echo", Enabled: true, Status: plugin.StatusPublished,
	}); err != nil {
		t.Fatalf("create skill: %v", err)
	}
	cmd := "run"
	if _, err := pluginStore.CreateMCPServer(ctx, plugin.CreateMCPServerParams{
		McpServerID: "mcp-echo", Name: "echo-mcp", TransportType: plugin.TransportStdio,
		Command: &cmd, Enabled: true, Status: plugin.StatusPublished,
	}); err != nil {
		t.Fatalf("create mcp: %v", err)
	}
	// Resolve the agent_id the same way the store does (name unique within team).
	agentRow, err := pg.NewAgentStore(c.Pool).GetAgentByTeamAndName(ctx, "team-1", "binder")
	if err != nil {
		t.Fatalf("resolve agent: %v", err)
	}
	agentID := agentRow.AgentID
	if err := pluginStore.ReplaceAgentSkills(ctx, agentID, []string{"skl-echo"}); err != nil {
		t.Fatalf("bind skills: %v", err)
	}
	if err := pluginStore.ReplaceAgentMCPServers(ctx, agentID, []plugin.AgentMCPLink{{McpServerID: "mcp-echo"}}); err != nil {
		t.Fatalf("bind mcps: %v", err)
	}

	// GET detail echoes the bound refs.
	w = agentDoJSON(t, r, http.MethodGet, "/api/agents/binder", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Skills) != 1 || resp.Skills[0].Name != "echo-skill" || resp.Skills[0].Version != "2.1.0" {
		t.Fatalf("echoed skills = %+v, want [{echo-skill 2.1.0}]", resp.Skills)
	}
	if len(resp.MCPServers) != 1 || resp.MCPServers[0].Name != "echo-mcp" {
		t.Fatalf("echoed mcps = %+v, want [{echo-mcp}]", resp.MCPServers)
	}
}
