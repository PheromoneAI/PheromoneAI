//go:build integration

package credentials_test

import (
	"bytes"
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
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	credhandler "github.com/PheromoneAI/pheromoneai/internal/agent/credentials/handler"
	agenthandler "github.com/PheromoneAI/pheromoneai/internal/agent/handler"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

// credEnv wires real PG + Redis behind a real agent handler (with the real
// credentials.Hook so publish mints AK/SK + bearer) + a credentialStore + an
// Authenticator. Seeds a team + admin user + admin agent_member row.
type credEnv struct {
	pool        *pgxpool.Pool
	agentH      *agenthandler.Handler
	credStore   credentials.Store
	auth        *credentials.Authenticator
	rdb         *redisstore.Client
	cipher      *crypto.Cipher
	engine      *gin.Engine
	agentID     string
	accessKey   string
	secretKey   string
	bearerToken string
}

func newCredEnv(t *testing.T) *credEnv {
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

	// Real cipher (32-byte key) shared by the hook + Authenticator + reveal.
	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}

	agentStore := pg.NewAgentStore(c.Pool)
	credStore := pg.NewCredentialStore(c.Pool, cipher)
	rbacStore := pg.NewRBACStore(c.Pool)
	r := rbac.New(rbacStore)
	credsHook := credentials.NewHook(credStore, cipher)

	// Agent handler with the REAL credentials hook.
	agentH := agenthandler.NewHandler(agentStore, r, rbacStore, nil, nil, credsHook, agenthandler.HandlerConfig{
		IDGen: func() (string, error) { return crypto.RandomBase62(6) },
	})

	// Redis for nonce replay protection + verification_token.
	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("redis open: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	// Authenticator uses the raw go-redis client (redisstore.Client embeds it).
	auth := credentials.NewAuthenticator(credStore, rdb.Client, cipher)
	t.Cleanup(auth.Close)

	engine := gin.New()
	g := engine.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, false)
		c.Next()
	})
	agentH.Register(g)

	return &credEnv{pool: c.Pool, agentH: agentH, credStore: credStore, auth: auth, rdb: rdb, cipher: cipher, engine: engine}
}

// createAndPublish creates a draft agent and publishes it, capturing the
// first-publish SK + bearer token from the response.
func (e *credEnv) createAndPublish(t *testing.T, name string) {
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
	if pub.SecretKey == "" || pub.DefaultBearerToken == "" || !pub.DisplayOnce {
		t.Fatalf("first publish must return secret_key + default_bearer_token + display_once; body=%s", w.Body.String())
	}
	e.secretKey = pub.SecretKey
	e.bearerToken = pub.DefaultBearerToken
	aksk, err := e.credStore.GetAKSK(context.Background(), e.agentID)
	if err != nil {
		t.Fatalf("GetAKSK after publish: %v", err)
	}
	e.accessKey = aksk.AccessKey
}

// authRouter mounts the Authenticator on /api/v1/agents/:id so we can drive it
// end-to-end (the real v1 run handler arrives with add-agent-external-api).
func (e *credEnv) authRouter() *gin.Engine {
	r := gin.New()
	g := r.Group("/api/v1/agents/:id", e.auth.AuthMiddleware())
	g.POST("/runs/wait", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	return r
}

// credAdminRouter mounts the credentials admin handler with a JWT-shim that sets
// the given claims (for verification-token freshness + reveal).
func credAdminRouter(e *credEnv, claims *crypto.Claims) *gin.Engine {
	ch := credhandler.NewHandler(e.credStore, rbac.New(pg.NewRBACStore(e.pool)), pg.NewRBACStore(e.pool), e.rdb, e.cipher, credhandler.HandlerConfig{})
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, "u_admin")
		c.Set(middleware.CtxIsAdmin, false)
		if claims != nil {
			c.Set(middleware.CtxTokenClaims, claims)
		}
		c.Next()
	})
	ch.Register(g)
	return r
}

func claimsAt(t time.Time) *crypto.Claims {
	return &crypto.Claims{RegisteredClaims: jwt.RegisteredClaims{IssuedAt: jwt.NewNumericDate(t)}}
}

func TestCredentials_PublishMintsAKSKAndBearer(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub1")

	aksk, err := e.credStore.GetAKSK(context.Background(), e.agentID)
	if err != nil {
		t.Fatalf("GetAKSK: %v", err)
	}
	if aksk.AccessKey == "" || aksk.SecretKeyEncrypted == "" {
		t.Fatal("aksk row must have access_key + encrypted secret")
	}
	sk, err := credentials.DecryptSK(e.cipher, aksk.SecretKeyEncrypted)
	if err != nil {
		t.Fatalf("DecryptSK: %v", err)
	}
	if sk != e.secretKey {
		t.Fatalf("decrypted SK %q != published %q", sk, e.secretKey)
	}
}

func TestCredentials_BearerAuthenticates(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub2")

	r := e.authRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", nil)
	req.Header.Set("Authorization", "Bearer "+e.bearerToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bearer auth = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestCredentials_HMACAuthenticates(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub3")

	body := []byte(`{"input":"hello"}`)
	r := e.authRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", bytes.NewReader(body))
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "nonce-1"
	req.Header.Set("X-Agent-Id", e.accessKey)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Signature", credentials.SignHMAC(e.secretKey, body, ts, nonce))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("hmac auth = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestCredentials_NonceReplayRejected(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub4")

	body := []byte(`{"input":"hello"}`)
	r := e.authRouter()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "nonce-replay"
	sign := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", bytes.NewReader(body))
		req.Header.Set("X-Agent-Id", e.accessKey)
		req.Header.Set("X-Timestamp", ts)
		req.Header.Set("X-Nonce", nonce)
		req.Header.Set("X-Signature", credentials.SignHMAC(e.secretKey, body, ts, nonce))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	if w := sign(); w.Code != http.StatusOK {
		t.Fatalf("first use = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if w := sign(); w.Code != http.StatusUnauthorized {
		t.Fatalf("replay = %d, want 401 (nonce_reused); body=%s", w.Code, w.Body.String())
	}
}

func TestCredentials_ResetInvalidatesOldSK(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub5")

	oldSK := e.secretKey
	oldAK := e.accessKey

	newSK, newAK, err := e.credStore.ResetAKSK(context.Background(), e.agentID)
	if err != nil {
		t.Fatalf("ResetAKSK: %v", err)
	}
	if newSK == oldSK || newAK == oldAK {
		t.Fatal("reset must produce a new AK/SK")
	}

	body := []byte(`{"input":"hello"}`)
	r := e.authRouter()
	ts := strconv.FormatInt(time.Now().Unix(), 10)

	// Old AK no longer resolves → HMAC with old creds fails.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", bytes.NewReader(body))
	req.Header.Set("X-Agent-Id", oldAK)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-old")
	req.Header.Set("X-Signature", credentials.SignHMAC(oldSK, body, ts, "nonce-old"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("old SK after reset = %d, want 401; body=%s", w.Code, w.Body.String())
	}

	// New AK/SK works.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+e.agentID+"/runs/wait", bytes.NewReader(body))
	req2.Header.Set("X-Agent-Id", newAK)
	req2.Header.Set("X-Timestamp", ts)
	req2.Header.Set("X-Nonce", "nonce-new")
	req2.Header.Set("X-Signature", credentials.SignHMAC(newSK, body, ts, "nonce-new"))
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("new SK = %d, want 200; body=%s", w2.Code, w2.Body.String())
	}
}

func TestCredentials_RevealFlow(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub6")

	// Fresh JWT claims (iat = now) so verification-token minting succeeds.
	r := credAdminRouter(e, claimsAt(time.Now()))

	// 1. reveal without verification_token → 401.
	w := doJSON(r, http.MethodPost, "/api/agents/pub6/access-key/reveal", `{}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("reveal without vt = %d, want 401", w.Code)
	}

	// 2. mint a verification_token.
	w = doJSON(r, http.MethodPost, "/api/auth/verification-token", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("mint vt = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var vt struct {
		VerificationToken string `json:"verification_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &vt)
	if vt.VerificationToken == "" {
		t.Fatal("empty verification_token")
	}

	// 3. reveal with the vt → returns the SK.
	w = doJSON(r, http.MethodPost, "/api/agents/pub6/access-key/reveal",
		`{"verification_token":"`+vt.VerificationToken+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reveal with vt = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var rev struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rev)
	if rev.SecretKey != e.secretKey {
		t.Fatalf("revealed SK %q != published %q", rev.SecretKey, e.secretKey)
	}

	// 4. reuse the vt → 401 (consumed, one-time).
	w = doJSON(r, http.MethodPost, "/api/agents/pub6/access-key/reveal",
		`{"verification_token":"`+vt.VerificationToken+`"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("reuse vt = %d, want 401", w.Code)
	}
}

func TestCredentials_VerificationTokenRejectsStaleJWT(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newCredEnv(t)
	e.createAndPublish(t, "pub7")

	// Stale JWT (iat 10min ago) → mint rejected.
	r := credAdminRouter(e, claimsAt(time.Now().Add(-10*time.Minute)))
	w := doJSON(r, http.MethodPost, "/api/auth/verification-token", `{}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("stale jwt mint = %d, want 401 (reauthentication_required)", w.Code)
	}
}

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
