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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agentmesh/agentmesh/internal/agent"
	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	exthandler "github.com/agentmesh/agentmesh/internal/agent/externalapi/handler"
	agenthandler "github.com/agentmesh/agentmesh/internal/agent/handler"
	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/internal/httpserver/middleware"
	"github.com/agentmesh/agentmesh/internal/rbac"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	redisstore "github.com/agentmesh/agentmesh/internal/store/redis"
	"github.com/agentmesh/agentmesh/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// extEnv wires real PG + Redis behind a real agent handler (with the real
// credentials.Hook so publish mints AK/SK + bearer) + an Authenticator + the
// external-API run handler. Seeds a team + admin user + admin agent_member.
type extEnv struct {
	pool        *pgxpool.Pool
	agentH      *agenthandler.Handler
	auth        *credentials.Authenticator
	extH        *exthandler.Handler
	engine      *gin.Engine // admin (JWT-shim) engine for create/publish
	agentID     string
	bearerToken string
}

func newExtEnv(t *testing.T) *extEnv {
	t.Helper()
	ctx := context.Background()
	pgH := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgH.ConnString)
	c, err := pg.Open(ctx, dbConfig(t, pgH.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}
	t.Cleanup(c.Close)

	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES ('u_admin', FALSE) ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('team-1','Alpha','u_admin') ON CONFLICT DO NOTHING;
		INSERT INTO team_members (team_id, user_id, role) VALUES ('team-1','u_admin','owner') ON CONFLICT DO NOTHING;
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}

	agentStore := pg.NewAgentStore(c.Pool)
	credStore := pg.NewCredentialStore(c.Pool, cipher)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	credsHook := credentials.NewHook(credStore, cipher)

	agentH := agenthandler.NewHandler(agentStore, r, rbacStore, nil, nil, credsHook, agenthandler.HandlerConfig{
		IDGen: func() (string, error) { return crypto.RandomBase62(6) },
	})

	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	auth := credentials.NewAuthenticator(credStore, rdb.Client, cipher)
	t.Cleanup(auth.Close)

	runStore := pg.NewRunStore(c.Pool)
	extH := exthandler.NewHandler(runStore, run.NewCreator(runStore), exthandler.HandlerConfig{
		StreamTimeout: 100 * time.Millisecond,
		WaitTimeout:   2 * time.Second,
		PollInterval:  50 * time.Millisecond,
	})

	// Admin engine (JWT-shim) for create/publish.
	adminEngine := gin.New()
	ag := adminEngine.Group("")
	ag.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, false)
		c.Next()
	})
	agentH.Register(ag)

	return &extEnv{pool: c.Pool, agentH: agentH, auth: auth, extH: extH, engine: adminEngine}
}

// extRouter mounts the external-API handler behind the real Authenticator
// middleware (the production wiring from cmd/gateway/main.go).
func (e *extEnv) extRouter() *gin.Engine {
	r := gin.New()
	g := r.Group("")
	e.extH.Register(g, e.auth.AuthMiddleware())
	return r
}

// createAndPublish creates a draft agent and publishes it, capturing the agent
// id + first-publish bearer token.
func (e *extEnv) createAndPublish(t *testing.T, name string) {
	t.Helper()
	w := doJSON(e.engine, http.MethodPost, "/api/teams/team-1/agents", `{"name":"`+name+`","soul":"be helpful"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body=%s", w.Code, w.Body.String())
	}
	var created agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	e.agentID = created.AgentID

	w = doJSON(e.engine, http.MethodPost, "/api/agents/"+name+"/publish", "")
	if w.Code != http.StatusOK {
		t.Fatalf("publish status = %d; body=%s", w.Code, w.Body.String())
	}
	var pub agent.AgentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &pub); err != nil {
		t.Fatalf("unmarshal publish: %v; body=%s", err, w.Body.String())
	}
	e.bearerToken = pub.DefaultBearerToken
	if e.bearerToken == "" {
		t.Fatalf("first publish must return default_bearer_token; body=%s", w.Body.String())
	}
}

func TestExternalAPI_NoAuthReturns401(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "noauth")

	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth status = %d, want 401; body=%s", w.Code, w.Body.String())
	}
}

func TestExternalAPI_AgentDisabled(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "dis1")
	agentID := e.agentID
	bearer := e.bearerToken

	// Disable the published agent, then call the external API. The
	// Authenticator middleware rejects non-published agents with agent_disabled
	// (403) before the handler runs.
	if w := doJSON(e.engine, http.MethodPost, "/api/agents/dis1/disable", ""); w.Code != http.StatusOK {
		t.Fatalf("disable status = %d; body=%s", w.Code, w.Body.String())
	}

	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/wait", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("disabled status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if code := errCodeStr(w.Body.Bytes()); code != "agent_disabled" {
		t.Errorf("error code = %q, want agent_disabled", code)
	}
}

func TestExternalAPI_BearerWritesRunAndWaitTerminal(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "wait1")
	agentID := e.agentID

	r := e.extRouter()
	// Start wait in a goroutine; it writes the pending run then polls.
	type result struct {
		w   *httptest.ResponseRecorder
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/wait", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+e.bearerToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		resCh <- result{w: w}
	}()

	// Poll PG for the pending run row, then flip it to success (simulating the
	// worker). The run_id is generated; find it by agent_id.
	var runID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := e.pool.QueryRow(context.Background(),
			`SELECT run_id FROM runs WHERE assistant_id=$1 ORDER BY created_at DESC LIMIT 1`, agentID).Scan(&runID)
		if err == nil && runID != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if runID == "" {
		t.Fatal("no run row written by wait endpoint")
	}

	// Verify the pending row + metadata_json.
	var source, status string
	var meta []byte
	if err := e.pool.QueryRow(context.Background(),
		`SELECT source, status, metadata_json FROM runs WHERE run_id=$1`, runID).Scan(&source, &status, &meta); err != nil {
		t.Fatalf("query run: %v", err)
	}
	if status != run.StatusPending {
		t.Errorf("run status = %q, want pending", status)
	}
	if source != run.SourceAPI {
		t.Errorf("run source = %q, want api", source)
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if m["source"] != "api" || m["auth_method"] != "bearer" {
		t.Errorf("metadata = %v, want source=api auth_method=bearer", m)
	}

	// Flip to success so wait returns 200.
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE runs SET status='success', completed_at=NOW(), output='"hello back"'::jsonb, total_tokens=7 WHERE run_id=$1`, runID); err != nil {
		t.Fatalf("flip run: %v", err)
	}

	select {
	case res := <-resCh:
		if res.w.Code != http.StatusOK {
			t.Fatalf("wait status = %d, want 200; body=%s", res.w.Code, res.w.Body.String())
		}
		var resp struct {
			RunID string `json:"run_id"`
			Total int32  `json:"total_tokens"`
		}
		if err := json.Unmarshal(res.w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.RunID != runID {
			t.Errorf("run_id = %q, want %q", resp.RunID, runID)
		}
		if resp.Total != 7 {
			t.Errorf("total_tokens = %d, want 7", resp.Total)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after run flipped to success")
	}
}

func TestExternalAPI_GetRunAfterStream(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "get1")
	agentID := e.agentID

	r := e.extRouter()
	// Hit stream: it writes the run + emits pending → timeout.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/stream", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.bearerToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("stream status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: pending") || !strings.Contains(body, "event: timeout") {
		t.Errorf("stream body missing pending/timeout events:\n%s", body)
	}

	// The pending run row should be retrievable via GET.
	var runID string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT run_id FROM runs WHERE assistant_id=$1 ORDER BY created_at DESC LIMIT 1`, agentID).Scan(&runID); err != nil {
		t.Fatalf("query run: %v", err)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+agentID+"/runs/"+runID, nil)
	getReq.Header.Set("Authorization", "Bearer "+e.bearerToken)
	gw := httptest.NewRecorder()
	r.ServeHTTP(gw, getReq)
	if gw.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200; body=%s", gw.Code, gw.Body.String())
	}
}

func TestExternalAPI_GetRunCrossAgent404(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cross1")
	ownerAgentID := e.agentID // owns the run we will insert

	// A second published agent + its bearer — used as the caller.
	e.createAndPublish(t, "cross2")
	callerAgentID := e.agentID
	callerBearer := e.bearerToken

	// Insert a run owned by cross1's agent directly.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status)
		 VALUES ('run-cross', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'pending')`, ownerAgentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.extRouter()
	// Query run-cross using cross2's bearer — :id=callerAgentID, but the run
	// belongs to ownerAgentID. The Authenticator passes (caller is published),
	// but the scoped GetRun returns no rows → 404.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+callerAgentID+"/runs/run-cross", nil)
	req.Header.Set("Authorization", "Bearer "+callerBearer)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-agent get status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
}

// --- shared helpers ------------------------------------------------------

func doJSON(r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func errCodeStr(b []byte) string {
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	c, _ := m["error"].(string)
	return c
}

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
		MaxConns: 5, MinConns: 1,
		MaxConnLifetime: time.Hour, MaxConnIdleTime: 30 * time.Minute,
		HealthCheckPeriod: time.Minute, StatementTimeout: 30 * time.Second,
	}
}
