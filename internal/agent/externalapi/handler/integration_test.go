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
	redis "github.com/redis/go-redis/v9"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	exthandler "github.com/PheromoneAI/pheromoneai/internal/agent/externalapi/handler"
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

// extEnv wires real PG + Redis behind a real agent handler (with the real
// credentials.Hook so publish mints AK/SK + bearer) + an Authenticator + the
// external-API run handler. Seeds a team + admin user + admin agent_member.
// sub is a real Redis Subscriber (the same one cmd/gateway wires); tests push
// events through rdb to drive the stream/wait loops.
type extEnv struct {
	pool           *pgxpool.Pool
	agentH         *agenthandler.Handler
	auth           *credentials.Authenticator
	extH           *exthandler.Handler
	sub            streambridge.Subscriber
	rdb            *redisstore.Client
	engine         *gin.Engine // admin (JWT-shim) engine for create/publish
	agentID        string
	bearerToken    string
	refTokenSigner *callback.RefTokenSigner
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

	// Real Redis Subscriber (the production gateway wiring). PG-fallback status
	// checker is nil here; the tests drive end events explicitly via the Publisher.
	sub, err := streambridge.NewSubscriber(rdb, streambridge.SubscriberOptions{
		Backend:         streambridge.BackendRedis,
		PGFallbackEvery: time.Minute,
	})
	if err != nil {
		t.Fatalf("new subscriber: %v", err)
	}
	t.Cleanup(func() { _ = sub.Close() })

	runStore := pg.NewRunStore(c.Pool)
	pub, err := streambridge.NewRedisPublisher(rdb, streambridge.PublisherConfig{
		Window: 5 * time.Millisecond, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}, nil)
	if err != nil {
		t.Fatalf("new publisher: %v", err)
	}
	t.Cleanup(func() { _ = pub.Close() })
	// refTokenSigner for async-MCP-callback: same secret/iss/aud the worker
	// would sign with (the gateway verifies). Fixed test secret (>= 32 chars).
	refTokenSigner := callback.NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
	extH := exthandler.NewHandler(runStore, run.NewCreator(runStore, run.WithCallbackStore(runStore)), exthandler.HandlerConfig{
		Subscriber:          sub,
		CancelStore:         runStore,
		Publisher:           pub,
		CallbackStore:       runStore,
		RefTokenSigner:      refTokenSigner,
		CallbackWaitTimeout: 2 * time.Second,
		RBACStore:           rbacStore,
		WaitTimeout:         2 * time.Second,
		HeartbeatGap:        100 * time.Millisecond,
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

	return &extEnv{pool: c.Pool, agentH: agentH, auth: auth, extH: extH, sub: sub, rdb: rdb, engine: adminEngine, refTokenSigner: refTokenSigner}
}

// publishEnd simulates the Worker emitting the end event for a run, by pushing
// it onto the Redis Stream + the notify channel the Subscriber drains on.
func (e *extEnv) publishEnd(t *testing.T, runID string, endData []byte) {
	t.Helper()
	ctx := context.Background()
	key := "run:" + runID + ":stream"
	if err := e.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: key,
		MaxLen: 5000, Approx: true,
		Values: map[string]any{"type": "end", "data": string(endData)},
	}).Err(); err != nil {
		t.Fatalf("xadd end: %v", err)
	}
	if err := e.rdb.Expire(ctx, key, time.Hour).Err(); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if err := e.rdb.Publish(ctx, "run:"+runID+":notify", "").Err(); err != nil {
		t.Fatalf("publish notify: %v", err)
	}
}

// extRouter mounts the external-API handler behind the real Authenticator
// middleware (the production wiring from cmd/gateway/main.go), plus the
// callback route on the bare group (no Authenticator — ref_token is the sole
// credential, mirroring RegisterCallback).
func (e *extEnv) extRouter() *gin.Engine {
	r := gin.New()
	g := r.Group("")
	e.extH.Register(g, e.auth.AuthMiddleware(), nil)
	e.extH.RegisterCallback(g, nil)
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

	// Emit the end event (Worker role) so the wait loop wakes and returns 200.
	endData, _ := json.Marshal(map[string]any{
		"status":       "success",
		"output":       json.RawMessage(`"hello back"`),
		"total_tokens": 7,
	})
	e.publishEnd(t, runID, endData)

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
		t.Fatal("wait did not return after end event published")
	}
}

func TestExternalAPI_GetRunAfterStream(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "get1")
	agentID := e.agentID

	r := e.extRouter()
	// Hit stream in a goroutine: it writes the run + emits pending, then blocks
	// on Subscribe until the end event arrives.
	type result struct{ w *httptest.ResponseRecorder }
	resCh := make(chan result, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/stream", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+e.bearerToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		resCh <- result{w: w}
	}()

	// Poll PG for the pending run row written by stream.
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
		t.Fatal("no run row written by stream endpoint")
	}

	// Emit end so ServeSSE closes the connection (pending + end in the body).
	e.publishEnd(t, runID, []byte(`{"status":"success"}`))
	select {
	case res := <-resCh:
		if res.w.Code != http.StatusOK {
			t.Fatalf("stream status = %d, want 200; body=%s", res.w.Code, res.w.Body.String())
		}
		body := res.w.Body.String()
		if !strings.Contains(body, "event: pending") || !strings.Contains(body, "event: end") {
			t.Errorf("stream body missing pending/end events:\n%s", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not return after end event")
	}

	// The pending run row should be retrievable via GET.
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

// sandboxEngine mounts the sandbox + join routes behind the JWT-shim (the
// admin-domain wiring from cmd/admin/main.go).
func (e *extEnv) sandboxEngine() *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, false)
		c.Next()
	})
	// ResolveAgent by name needs the agent to exist + the caller to be a member.
	// u_admin is the team owner (seeded), so RequireAgentRole short-circuits.
	rbacMW := rbac.New(pg.NewRBACStore(e.pool))
	e.extH.RegisterSandbox(g, rbacMW)
	e.extH.RegisterJoin(g)
	e.extH.RegisterCancel(g)
	return r
}

// TestSandbox_DraftAgentEndToEnd verifies a draft (unpublished) agent runs in
// the sandbox: the run row is written with source=sandbox + metadata.sandbox,
// and the SSE stream forwards the token + end events the "worker" publishes.
func TestSandbox_DraftAgentEndToEnd(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	// Create a DRAFT agent (do NOT publish) — the sandbox must accept it.
	w := doJSON(e.engine, http.MethodPost, "/api/teams/team-1/agents", `{"name":"sb1","soul":"be helpful"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create draft status = %d; body=%s", w.Code, w.Body.String())
	}
	var created agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	agentID := created.AgentID

	r := e.sandboxEngine()
	// Drive the run in a goroutine: publish a token then end after the stream
	// has subscribed. The run_id is generated, so we capture it from PG.
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/agents/sb1/sandbox/runs/stream",
			strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		done <- w
	}()

	// Wait for the pending run row, then publish token + end.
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
		t.Fatal("sandbox did not write a run row")
	}

	// Verify source=sandbox + metadata.sandbox=true (the Worker's bypass flag).
	var source, status string
	var meta []byte
	if err := e.pool.QueryRow(context.Background(),
		`SELECT source, status, metadata_json FROM runs WHERE run_id=$1`, runID).Scan(&source, &status, &meta); err != nil {
		t.Fatalf("query run: %v", err)
	}
	if source != "sandbox" {
		t.Errorf("source = %q, want sandbox", source)
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if m["sandbox"] != true || m["operator_user_id"] != "u_admin" {
		t.Errorf("metadata = %v, want sandbox=true operator_user_id=u_admin", m)
	}

	// Publish a token + end (Worker role) to drive the SSE loop to completion.
	if err := e.rdb.XAdd(context.Background(), &redis.XAddArgs{
		Stream: "run:" + runID + ":stream", MaxLen: 5000, Approx: true,
		Values: map[string]any{"type": "token", "data": `{"delta":"hi"}`},
	}).Err(); err != nil {
		t.Fatalf("xadd token: %v", err)
	}
	e.publishEnd(t, runID, []byte(`{"status":"success"}`))

	select {
	case w := <-done:
		if w.Code != http.StatusOK {
			t.Fatalf("sandbox stream status = %d; body=%s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, "event: pending") || !strings.Contains(body, "event: token") || !strings.Contains(body, "event: end") {
			t.Errorf("sandbox body missing pending/token/end:\n%s", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sandbox stream did not return after end")
	}
}

// TestSandbox_ThreadIDMissingPrefix400 verifies a caller-supplied thread_id
// without the sandbox- prefix is rejected before any run is written.
func TestSandbox_ThreadIDMissingPrefix400(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	w := doJSON(e.engine, http.MethodPost, "/api/teams/team-1/agents", `{"name":"sb2","soul":"x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	r := e.sandboxEngine()
	w = doJSON(r, http.MethodPost, "/api/agents/sb2/sandbox/runs/stream",
		`{"input":[{"role":"user","content":"hi"}],"thread_id":"prod-1"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if code := errCodeStr(w.Body.Bytes()); code != "sandbox_thread_id_invalid" {
		t.Errorf("code = %q, want sandbox_thread_id_invalid", code)
	}
}

// TestJoin_ReconnectLastEventID verifies join resumes from Last-Event-ID: after
// a run ends, joining with the last seen entry id replays nothing new but the
// end frame is already gone (Stream drained past it). We assert the join path
// serves the run and a fresh join (empty lastEventID) replays the end.
func TestJoin_FreshReplaysEnd(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "jn1")
	agentID := e.agentID

	// Insert a terminal run directly + publish its end to Redis (Worker role).
	runID := "run-join-1"
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status)
		 VALUES ($1, 'sandbox-t', $2, 'sandbox', '[]'::jsonb, '{}'::jsonb, 'success')`, runID, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	e.publishEnd(t, runID, []byte(`{"status":"success"}`))

	r := e.sandboxEngine()
	req := httptest.NewRequest(http.MethodGet, "/api/threads/sandbox-t/runs/"+runID+"/join", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("join status = %d; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "event: end") {
		t.Errorf("join body missing end:\n%s", w.Body.String())
	}
}

// TestJoin_EventLogExpired410 verifies a join with a Last-Event-ID pointing at
// a gone Stream (TTL-expired) returns 410 before the SSE upgrade.
func TestJoin_EventLogExpired410(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "jn2")
	agentID := e.agentID
	runID := "run-join-2"
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status)
		 VALUES ($1, 'sandbox-t', $2, 'sandbox', '[]'::jsonb, '{}'::jsonb, 'success')`, runID, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	// No Redis Stream exists for this run → Last-Event-ID resume is expired.
	r := e.sandboxEngine()
	req := httptest.NewRequest(http.MethodGet, "/api/threads/sandbox-t/runs/"+runID+"/join", nil)
	req.Header.Set("Last-Event-ID", "0-5")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusGone {
		t.Fatalf("join status = %d, want 410; body=%s", w.Code, w.Body.String())
	}
	if code := errCodeStr(w.Body.Bytes()); code != "event_log_expired" {
		t.Errorf("code = %q, want event_log_expired", code)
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
