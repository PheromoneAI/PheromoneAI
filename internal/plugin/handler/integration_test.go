//go:build integration

package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	pluginhandler "github.com/PheromoneAI/pheromoneai/internal/plugin/handler"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// pluginIntegrationEnv wires real PG + MinIO + Redis behind a real plugin
// handler + loader, seeded with a team + agent + platform-admin user.
func pluginIntegrationEnv(t *testing.T) (*gin.Engine, *pg.Client, *storage.MinIOStore, *plugin.Loader, *redisstore.Client, func()) {
	t.Helper()
	ctx := context.Background()

	pgH := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgH.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, pgH.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}

	// Seed team + agent + platform-admin user + an agent_member row so
	// RequireAgentRole admits the admin.
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES ('u_admin', TRUE) ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','Team1','u_admin') ON CONFLICT DO NOTHING;
		INSERT INTO team_members (team_id, user_id, role) VALUES ('t1','u_admin','owner') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES ('agent_1','writer','t1','u_admin') ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// MinIO + real ObjectStore (auto-create the bucket).
	minioH := dbtest.NewMinIO(ctx, t)
	objStore, err := storage.NewMinIOStore(ctx, config.ObjectStoreConfig{
		Endpoint:   minioH.Endpoint,
		AccessKey:  minioH.AccessKey,
		SecretKey:  minioH.SecretKey,
		Bucket:     minioH.Bucket,
		Region:     "us-east-1",
		AutoCreate: true,
	})
	if err != nil {
		t.Fatalf("NewMinIOStore: %v", err)
	}

	// Redis for Pub/Sub invalidation.
	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}

	cipher, _ := crypto.NewCipher(make([]byte, 32))
	pluginStore := pg.NewPluginStore(c.Pool)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	loader := plugin.NewLoader(pluginStore, objStore, cipher)
	// Unique id generators (atomic counters) so multiple uploads in one test
	// don't collide on skill_id/mcp_server_id.
	var skillSeq, mcpSeq atomic.Int64
	h := pluginhandler.NewHandler(pluginStore, r, rbacStore, objStore, cipher, loader, rdb, pluginhandler.HandlerConfig{
		SkillIDGen: func() (string, error) { return "int" + strconv.FormatInt(skillSeq.Add(1), 10), nil },
		MCPIDGen:   func() (string, error) { return "intm" + strconv.FormatInt(mcpSeq.Add(1), 10), nil },
	})

	// Start the invalidation subscriber so Pub/Sub drops the loader cache.
	subCtx, cancel := context.WithCancel(ctx)
	sub := plugin.NewInvalidationSubscriber(loader, rdb, nil)
	go func() { _ = sub.Run(subCtx) }()

	engine := gin.New()
	g := engine.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, true)
		c.Next()
	})
	h.Register(g)

	cleanup := func() {
		cancel()
		_ = rdb.Close()
		c.Close()
	}
	return engine, c, objStore, loader, rdb, cleanup
}

// dbConfig parses a postgres:// testcontainer URL into a config.DatabaseConfig
// so pg.Open hits the mapped port (testcontainers uses a random host port).
// Mirrors the helper in internal/team/handler/integration_test.go.
func dbConfig(t *testing.T, connStr string) config.DatabaseConfig {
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
		MaxConns: 5, MinConns: 1, StatementTimeout: 30 * time.Second,
	}
}

func multipartBody(t *testing.T, fields map[string]string, fileContent string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if fileContent != "" {
		fw, _ := w.CreateFormFile("skill_md", "SKILL.md")
		fw.Write([]byte(fileContent))
	}
	w.Close()
	return body, w.FormDataContentType()
}

// Scenario: 上传 SKILL → 关联 Agent → LoadCapabilities 拿到 SKILL.md 内容；
// 改 Agent skills → Pub/Sub 失效 → 重新加载拿到新内容。
func TestPluginHandler_UploadLinkLoadInvalidate(t *testing.T) {
	engine, c, _, loader, _, cleanup := pluginIntegrationEnv(t)
	defer cleanup()
	ctx := context.Background()

	// 1. Upload a SKILL.md via the admin handler (platform admin → builtin).
	md := "---\nname: writer\ndescription: writes prose\n---\nYou write well."
	body, ct := multipartBody(t, map[string]string{"name": "writer"}, md)
	req := httptest.NewRequest(http.MethodPost, "/api/skills", body)
	req.Header.Set("Content-Type", ct)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload skill: %d body=%s", w.Code, w.Body.String())
	}
	var created plugin.CreateSkillResponse
	json.Unmarshal(w.Body.Bytes(), &created)
	skillID := created.SkillID

	// 2. Link the skill to the agent (PUT skills).
	linkBody, _ := json.Marshal(plugin.PutAgentSkillsRequest{skillID})
	req = httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/skills", bytes.NewBuffer(linkBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("link skills: %d body=%s", w.Code, w.Body.String())
	}

	// 3. LoadCapabilities returns the skill with its SKILL.md content.
	caps, err := loader.LoadCapabilities(ctx, "agent_1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.Skills) != 1 || !strings.Contains(caps.Skills[0].Content, "You write well") {
		t.Fatalf("caps.Skills = %+v", caps.Skills)
	}

	// 4. Upload a second skill and relink (full replace) — the cache should be
	//    invalidated via Pub/Sub so the next load reflects the new set.
	md2 := "---\nname: editor\ndescription: edits\n---\nYou edit well."
	body2, ct2 := multipartBody(t, map[string]string{"name": "editor"}, md2)
	req = httptest.NewRequest(http.MethodPost, "/api/skills", body2)
	req.Header.Set("Content-Type", ct2)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	var created2 plugin.CreateSkillResponse
	json.Unmarshal(w.Body.Bytes(), &created2)

	linkBody2, _ := json.Marshal(plugin.PutAgentSkillsRequest{created2.SkillID})
	req = httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/skills", bytes.NewBuffer(linkBody2))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("relink: %d body=%s", w.Code, w.Body.String())
	}

	// 5. Poll LoadCapabilities until the cache invalidates and the new skill
	//    appears (Pub/Sub is async; 60s TTL is the fallback).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		caps, err := loader.LoadCapabilities(ctx, "agent_1")
		if err == nil && len(caps.Skills) == 1 && caps.Skills[0].SkillID == created2.SkillID {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	caps, err = loader.LoadCapabilities(ctx, "agent_1")
	if err != nil || len(caps.Skills) != 1 || caps.Skills[0].SkillID != created2.SkillID {
		t.Fatalf("after relink+invalidate: caps=%+v err=%v (cache not invalidated)", caps, err)
	}
	_ = c
}

// Scenario: PUT mcp-servers with encrypted headers → LoadCapabilities returns
// decrypted plaintext headers.
func TestPluginHandler_MCPEncryptDecryptRoundTrip(t *testing.T) {
	engine, _, _, loader, _, cleanup := pluginIntegrationEnv(t)
	defer cleanup()
	ctx := context.Background()

	// Create an MCP server with a sensitive header.
	body, _ := json.Marshal(plugin.CreateMCPServerRequest{
		Name: "weather", TransportType: plugin.TransportSSE,
		ServerURL: strPtr("https://mcp.example.com/sse"),
		Headers:   map[string]any{"Authorization": "Bearer super-secret"},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/mcp-servers", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create mcp: %d body=%s", w.Code, w.Body.String())
	}
	var mcpResp plugin.CreateMCPServerResponse
	json.Unmarshal(w.Body.Bytes(), &mcpResp)

	// Link the MCP server to the agent.
	linkBody, _ := json.Marshal(plugin.PutAgentMCPServersRequest{
		{McpServerID: mcpResp.McpServerID},
	})
	req = httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/mcp-servers", bytes.NewBuffer(linkBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("link mcp: %d body=%s", w.Code, w.Body.String())
	}

	// LoadCapabilities returns the decrypted Authorization header.
	caps, err := loader.LoadCapabilities(ctx, "agent_1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.MCPServers) != 1 {
		t.Fatalf("mcps = %d, want 1", len(caps.MCPServers))
	}
	if caps.MCPServers[0].Headers["Authorization"] != "Bearer super-secret" {
		t.Fatalf("Authorization = %v, want decrypted plaintext", caps.MCPServers[0].Headers["Authorization"])
	}
}

// Scenario: PATCH tool-groups with a registered group → 204; LoadCapabilities
// reflects the subset.
func TestPluginHandler_PatchToolGroups(t *testing.T) {
	engine, _, _, loader, _, cleanup := pluginIntegrationEnv(t)
	defer cleanup()
	ctx := context.Background()

	// Register a real group so the validation passes.
	registerTestGroup(t, "testgroup")
	groups := []string{"testgroup"}
	body, _ := json.Marshal(plugin.PatchAgentToolGroupsRequest{ToolGroups: &groups})
	req := httptest.NewRequest(http.MethodPatch, "/api/teams/t1/agents/writer/tool-groups", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("patch tool-groups: %d body=%s", w.Code, w.Body.String())
	}

	caps, err := loader.LoadCapabilities(ctx, "agent_1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	found := false
	for _, g := range caps.ToolGroups {
		if g.Name == "testgroup" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool groups = %+v, want testgroup", caps.ToolGroups)
	}
}

// registerTestGroup registers a ToolGroup under name if not already present
// (RegisterGroup panics on duplicates, and integration tests share a process).
func registerTestGroup(t *testing.T, name string) {
	t.Helper()
	if _, ok := plugin.GetGroup(name); ok {
		return
	}
	plugin.RegisterGroup(name, plugin.ToolGroup{Name: name})
}

func strPtr(s string) *string { return &s }

// Scenario (§4.4): 绑定 pending / 下架 skill 被拒 → 400 skill_not_found；
// 绑定 published+enabled 成功 → 204。
func TestPluginHandler_BindRejectsUnpublishable(t *testing.T) {
	engine, c, _, _, _, cleanup := pluginIntegrationEnv(t)
	defer cleanup()
	ctx := context.Background()

	store := pg.NewPluginStore(c.Pool)
	// pending skill — not bindable.
	if _, err := store.CreateSkill(ctx, plugin.CreateSkillParams{
		SkillID: "skl-pending", Name: "pending", SkillSource: plugin.SkillSourceOrganization,
		StorageURL: "s3://p", Enabled: true, Status: plugin.StatusPending,
	}); err != nil {
		t.Fatalf("create pending: %v", err)
	}
	// published but disabled — not bindable.
	if _, err := store.CreateSkill(ctx, plugin.CreateSkillParams{
		SkillID: "skl-disabled", Name: "disabled", SkillSource: plugin.SkillSourceOrganization,
		StorageURL: "s3://d", Enabled: false, Status: plugin.StatusPublished,
	}); err != nil {
		t.Fatalf("create disabled: %v", err)
	}
	// published + enabled — bindable.
	if _, err := store.CreateSkill(ctx, plugin.CreateSkillParams{
		SkillID: "skl-ok", Name: "ok", SkillSource: plugin.SkillSourceBuiltin,
		StorageURL: "s3://ok", Enabled: true, Status: plugin.StatusPublished,
	}); err != nil {
		t.Fatalf("create ok: %v", err)
	}

	// Bind pending → 400.
	body, _ := json.Marshal(plugin.PutAgentSkillsRequest{"skl-pending"})
	req := httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/skills", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bind pending = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errBody map[string]any
	json.Unmarshal(w.Body.Bytes(), &errBody)
	if errBody["error"] != "skill_not_found" {
		t.Fatalf("bind pending error = %v, want skill_not_found", errBody["error"])
	}

	// Bind disabled → 400.
	body, _ = json.Marshal(plugin.PutAgentSkillsRequest{"skl-disabled"})
	req = httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/skills", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bind disabled = %d, want 400", w.Code)
	}

	// Bind published+enabled → 204.
	body, _ = json.Marshal(plugin.PutAgentSkillsRequest{"skl-ok"})
	req = httptest.NewRequest(http.MethodPut, "/api/teams/t1/agents/writer/skills", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("bind ok = %d, want 204; body=%s", w.Code, w.Body.String())
	}
}
