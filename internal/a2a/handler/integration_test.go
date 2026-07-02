//go:build integration

package handler_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	a2ahandler "github.com/PheromoneAI/pheromoneai/internal/a2a/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	agenthandler "github.com/PheromoneAI/pheromoneai/internal/agent/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// a2aEnv wires real PG + Redis behind a real agent handler (publish mints creds
// + rebuilds the Agent Card) + an Authenticator + the A2A handler + a Service
// Token signer. Seeds two teams (team-1, team-2) + an admin user.
type a2aEnv struct {
	pool      *pgxpool.Pool
	agentH    *agenthandler.Handler
	auth      *credentials.Authenticator
	a2aH      *a2ahandler.Handler
	engine    *gin.Engine // admin (JWT-shim) engine for create/publish
	svcSigner *a2a.ServiceTokenSigner
	jwtMW     gin.HandlerFunc
	rbacStore rbac.Store
}

func newA2AEnv(t *testing.T) *a2aEnv {
	t.Helper()
	ctx := context.Background()
	pgH := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgH.ConnString)
	c, err := pg.Open(ctx, a2aDBConfig(t, pgH.ConnString))
	if err != nil {
		t.Fatalf("pg.Open: %v", err)
	}
	t.Cleanup(c.Close)

	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id, is_platform_admin) VALUES ('u_admin', FALSE) ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('team-1','Alpha','u_admin') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('team-2','Beta','u_admin') ON CONFLICT DO NOTHING;
		INSERT INTO team_members (team_id, user_id, role) VALUES ('team-1','u_admin','owner') ON CONFLICT DO NOTHING;
		INSERT INTO team_members (team_id, user_id, role) VALUES ('team-2','u_admin','owner') ON CONFLICT DO NOTHING;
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
		IDGen:         func() (string, error) { return crypto.RandomBase62(6) },
		CardRebuilder: &a2aCardRebuilder{store: agentStore, base: "https://gw.example.com"},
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
	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 5 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, nil)
	if err != nil {
		t.Fatalf("new publisher: %v", err)
	}
	t.Cleanup(func() { _ = pub.Close() })

	userStore := pg.NewUserStore(c.Pool)
	signer, err := crypto.NewSigner(crypto.SignerConfig{
		Secret: []byte("0123456789abcdef0123456789abcdef"), Issuer: "pheromoneai", Audience: "pheromoneai-web",
	})
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	jwtMW := middleware.NewJWT(signer, userStore)

	svcSigner, err := a2a.NewServiceTokenSigner(crypto.SignerConfig{
		Secret: []byte("0123456789abcdef0123456789abcdef"), Issuer: "pheromoneai", Audience: "pheromoneai-web",
	})
	if err != nil {
		t.Fatalf("NewServiceTokenSigner: %v", err)
	}

	a2aH := a2ahandler.NewHandler(a2ahandler.HandlerConfig{
		CardStore:     agentStore,
		DiscoverStore: agentStore,
		RunStore:      runStore,
		CancelStore:   runStore,
		Publisher:     pub,
		RBACStore:     rbacStore,
		Creator:       run.NewCreator(runStore),
		GatewayBase:   "https://gw.example.com",
	})

	adminEngine := gin.New()
	ag := adminEngine.Group("")
	ag.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, false)
		c.Next()
	})
	agentH.Register(ag)

	return &a2aEnv{
		pool: c.Pool, agentH: agentH, auth: auth, a2aH: a2aH,
		engine: adminEngine, svcSigner: svcSigner, jwtMW: jwtMW, rbacStore: rbacStore,
	}
}

// a2aCardRebuilder is the cmd/admin cardRebuilder adapter, reused in tests.
type a2aCardRebuilder struct {
	store a2a.CardEndpointStore
	base  string
}

func (c *a2aCardRebuilder) RebuildCard(ctx context.Context, agentID string) {
	old, _ := c.store.GetAgentForCard(ctx, agentID)
	card := a2a.MaybeRebuildAgentCard(ctx, c.store, agentID, c.base, old.Card)
	_ = c.store.UpdateAgentCard(ctx, agentID, card)
}

// a2aDBConfig mirrors the external-API integration test's dbConfig.
func a2aDBConfig(t *testing.T, connStr string) config.DatabaseConfig {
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

// createAndPublish creates an agent in teamID + visibility, then publishes it
// (which rebuilds the Agent Card). Returns the agent_id.
func (e *a2aEnv) createAndPublish(t *testing.T, name, teamID, visibility, soul string) string {
	t.Helper()
	w := httptest.NewRecorder()
	body := `{"name":"` + name + `","soul":"` + soul + `","visibility":"` + visibility + `","team_id":"` + teamID + `"}`
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/api/teams/"+teamID+"/agents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	e.engine.ServeHTTP(w, req)
	if w.Code != 200 && w.Code != 201 {
		t.Fatalf("create agent: %d %s", w.Code, w.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	agentID, _ := created["agent_id"].(string)
	if agentID == "" {
		// Some handlers return id under "id"; check both.
		agentID, _ = created["id"].(string)
	}
	if agentID == "" {
		t.Fatalf("no agent_id in create response: %s", w.Body.String())
	}
	// Publish (rebuilds card).
	wp := httptest.NewRecorder()
	reqp := httptest.NewRequestWithContext(context.Background(), "POST", "/api/agents/"+name+"/publish", nil)
	e.engine.ServeHTTP(wp, reqp)
	if wp.Code != 200 {
		t.Fatalf("publish agent %s: %d %s", name, wp.Code, wp.Body.String())
	}
	return agentID
}

// a2aRouter mounts the A2A handler behind A2AAuth (Service Token + JWT +
// external Bearer/HMAC), mirroring cmd/gateway.
func (e *a2aEnv) a2aRouter() *gin.Engine {
	r := gin.New()
	g := r.Group("")
	auth := a2ahandler.A2AAuth(a2ahandler.AuthDeps{
		ServiceToken: e.svcSigner,
		JWT:          e.jwtMW,
		External:     e.auth,
	})
	e.a2aH.Register(g, auth)
	return r
}

// svcTokenFor mints a Service Token for (agentID, teamID).
func (e *a2aEnv) svcTokenFor(t *testing.T, agentID, teamID string) string {
	t.Helper()
	tok, err := e.svcSigner.Sign(agentID, teamID, time.Hour)
	if err != nil {
		t.Fatalf("sign svc token: %v", err)
	}
	return tok
}

func TestA2AIntegration_PublishRebuildsCard(t *testing.T) {
	e := newA2AEnv(t)
	agentID := e.createAndPublish(t, "translator", "team-1", "public", "translate things")

	// publish should have written agents.agent_card.
	var card []byte
	err := e.pool.QueryRow(context.Background(),
		`SELECT agent_card FROM agents WHERE agent_id = $1`, agentID).Scan(&card)
	if err != nil {
		t.Fatalf("read agent_card: %v", err)
	}
	if len(card) == 0 {
		t.Fatal("agent_card empty after publish")
	}
	var c a2a.AgentCard
	if err := json.Unmarshal(card, &c); err != nil {
		t.Fatalf("unmarshal card: %v", err)
	}
	if c.Name != "translator" || c.Visibility != "public" || c.ProtocolVersion != "0.3.0" {
		t.Errorf("card = %+v", c)
	}
	if c.URL != "https://gw.example.com/agents/"+agentID+"/.well-known/agent-card.json" {
		t.Errorf("card URL = %q", c.URL)
	}
}

func TestA2AIntegration_WellKnownPublic(t *testing.T) {
	e := newA2AEnv(t)
	agentID := e.createAndPublish(t, "translator", "team-1", "public", "translate")

	r := e.a2aRouter()
	// A Service-Token caller from a different team can read a public card.
	tok := e.svcTokenFor(t, "agent-caller", "team-2")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/agents/"+agentID+"/.well-known/agent-card.json", nil)
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"translator"`) {
		t.Errorf("body = %s", w.Body.String())
	}
}

func TestA2AIntegration_WellKnownPrivateCrossTeamRejected(t *testing.T) {
	e := newA2AEnv(t)
	agentID := e.createAndPublish(t, "secret", "team-1", "private", "secret agent")

	r := e.a2aRouter()
	// A Service-Token caller from team-2 cannot read team-1's private card.
	tok := e.svcTokenFor(t, "agent-caller", "team-2")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/agents/"+agentID+"/.well-known/agent-card.json", nil)
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "agent_not_visible") {
		t.Fatalf("status=%d body=%s, want 403 agent_not_visible", w.Code, w.Body.String())
	}
}

func TestA2AIntegration_DiscoverVisibility(t *testing.T) {
	e := newA2AEnv(t)
	e.createAndPublish(t, "alpha-pub", "team-1", "public", "a")
	e.createAndPublish(t, "alpha-priv", "team-1", "private", "b")
	e.createAndPublish(t, "beta-priv", "team-2", "private", "c")

	r := e.a2aRouter()
	// A team-1 caller sees alpha-pub + alpha-priv (same team) + beta-priv is
	// private cross-team (excluded); alpha-pub is public so visible regardless.
	tok := e.svcTokenFor(t, "agent-caller", "team-1")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/a2a/agents", nil)
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, w.Body.String())
	}
	names := map[string]bool{}
	for _, a := range resp.Agents {
		if n, ok := a["name"].(string); ok {
			names[n] = true
		}
	}
	if !names["alpha-pub"] || !names["alpha-priv"] {
		t.Errorf("missing same-team agents; got %v", names)
	}
	if names["beta-priv"] {
		t.Errorf("cross-team private agent should be hidden; got %v", names)
	}
}

func TestA2AIntegration_SendTaskCreatesRun(t *testing.T) {
	e := newA2AEnv(t)
	targetID := e.createAndPublish(t, "target", "team-1", "public", "target agent")

	r := e.a2aRouter()
	tok := e.svcTokenFor(t, "agent-caller", "team-1")
	w := httptest.NewRecorder()
	body := `{"agent_id":"` + targetID + `","message":"hi","wait_mode":true}`
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(body))
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp struct {
		TaskID    string `json:"task_id"`
		Status    string `json:"status"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.TaskID == "" || resp.Status != "pending" {
		t.Errorf("resp = %+v", resp)
	}
	if !strings.HasPrefix(resp.SessionID, "a2a-session-") {
		t.Errorf("session_id = %q", resp.SessionID)
	}
	// The runs row carries the A2A caller binding columns.
	var callerAgentID, callerRunID *string
	var waitMode *bool
	err := e.pool.QueryRow(context.Background(),
		`SELECT caller_agent_id, caller_run_id, a2a_wait_mode FROM runs WHERE run_id = $1`,
		resp.TaskID).Scan(&callerAgentID, &callerRunID, &waitMode)
	if err != nil {
		t.Fatalf("read run: %v", err)
	}
	if callerAgentID == nil || *callerAgentID != "agent-caller" {
		t.Errorf("caller_agent_id = %v", callerAgentID)
	}
	if waitMode == nil || !*waitMode {
		t.Errorf("a2a_wait_mode = %v", waitMode)
	}
}

func TestA2AIntegration_SendTaskPrivateCrossTeamRejected(t *testing.T) {
	e := newA2AEnv(t)
	targetID := e.createAndPublish(t, "secret", "team-1", "private", "secret")

	r := e.a2aRouter()
	tok := e.svcTokenFor(t, "agent-caller", "team-2")
	w := httptest.NewRecorder()
	body := `{"agent_id":"` + targetID + `","message":"hi"}`
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(body))
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "agent_not_visible") {
		t.Fatalf("status=%d body=%s, want 403 agent_not_visible", w.Code, w.Body.String())
	}
}

func TestA2AIntegration_GetTaskScopedByCaller(t *testing.T) {
	e := newA2AEnv(t)
	targetID := e.createAndPublish(t, "target", "team-1", "public", "target")

	// Create a task as agent-caller.
	r := e.a2aRouter()
	tok := e.svcTokenFor(t, "agent-caller", "team-1")
	w := httptest.NewRecorder()
	body := `{"agent_id":"` + targetID + `","message":"hi","wait_mode":true}`
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(body))
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	var sendResp struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sendResp)

	// agent-caller can GET it.
	wg := httptest.NewRecorder()
	reqg := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/get", strings.NewReader(`{"task_id":"`+sendResp.TaskID+`"}`))
	reqg.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(wg, reqg)
	if wg.Code != 200 {
		t.Fatalf("get own task: %d %s", wg.Code, wg.Body.String())
	}

	// A different caller (agent-other) gets 404.
	tok2 := e.svcTokenFor(t, "agent-other", "team-1")
	wg2 := httptest.NewRecorder()
	reqg2 := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/get", strings.NewReader(`{"task_id":"`+sendResp.TaskID+`"}`))
	reqg2.Header.Set("X-Service-Token", tok2)
	r.ServeHTTP(wg2, reqg2)
	if wg2.Code != 404 {
		t.Errorf("cross-caller get: %d, want 404 (body=%s)", wg2.Code, wg2.Body.String())
	}
}

func TestA2AIntegration_CancelTask(t *testing.T) {
	e := newA2AEnv(t)
	targetID := e.createAndPublish(t, "target", "team-1", "public", "target")

	r := e.a2aRouter()
	tok := e.svcTokenFor(t, "agent-caller", "team-1")
	// send
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"`+targetID+`","message":"hi","wait_mode":true}`))
	req.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(w, req)
	var sendResp struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sendResp)

	// cancel
	wc := httptest.NewRecorder()
	reqc := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/cancel", strings.NewReader(`{"task_id":"`+sendResp.TaskID+`"}`))
	reqc.Header.Set("X-Service-Token", tok)
	r.ServeHTTP(wc, reqc)
	if wc.Code != 202 {
		t.Fatalf("cancel: %d %s", wc.Code, wc.Body.String())
	}
}
