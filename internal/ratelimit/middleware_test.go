package ratelimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// recordingMetrics records Breach/RedisError calls for assertion.
type recordingMetrics struct {
	breaches    []breachCall
	redisErrors []string
	durations   []float64
}

type breachCall struct {
	agentID   string
	dimension string
}

func (m *recordingMetrics) Breach(agentID, dimension string) {
	m.breaches = append(m.breaches, breachCall{agentID, dimension})
}
func (m *recordingMetrics) RedisError(op string)    { m.redisErrors = append(m.redisErrors, op) }
func (m *recordingMetrics) CheckDuration(s float64) { m.durations = append(m.durations, s) }

// fakeStore is an in-memory QuotaStore for middleware tests.
type fakeStore struct {
	cfg  QuotaConfig
	err  error
	gots int
}

func (s *fakeStore) Get(_ context.Context, agentID string) (QuotaConfig, error) {
	s.gots++
	if s.err != nil {
		return QuotaConfig{}, s.err
	}
	if s.cfg.AgentID == "" {
		s.cfg.AgentID = agentID
	}
	return s.cfg, nil
}
func (s *fakeStore) Upsert(_ context.Context, q QuotaConfig) error { s.cfg = q; return nil }
func (s *fakeStore) Delete(_ context.Context, _ string) error      { s.cfg = QuotaConfig{}; return nil }

var fixedNow = time.Date(2026, 6, 30, 12, 34, 56, 0, time.UTC)

// mwTest builds a gin engine with a bearer-token setter (so ResolveCaller
// resolves to "token:tok-1") + the QuotaMiddleware + a 200 OK handler.
func mwTest(t *testing.T, cfg QuotaConfig, f *fakeRedis, m Metrics) (*gin.Engine, *recordingMetrics) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	store := &fakeStore{cfg: cfg}
	cache := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	counter := NewRedisCounter(f)
	if m == nil {
		m = &recordingMetrics{}
	}
	rec, _ := m.(*recordingMetrics)
	r.POST("/api/v1/agents/:id/runs/stream",
		setBearer("tok-1"),
		QuotaMiddleware(MiddlewareDeps{
			Store:   cache,
			Counter: counter,
			Config:  DefaultConfig(),
			Metrics: m,
			NowFunc: func() time.Time { return fixedNow },
		}),
		func(c *gin.Context) {
			c.Status(http.StatusOK)
			_, _ = c.Writer.Write([]byte("ok"))
		})
	return r, rec
}

// setBearer sets the ctx key the Authenticator would set, so ResolveCaller
// resolves to "token:<id>" (Bearer path).
func setBearer(tokenID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("auth_api_token_id", tokenID)
		c.Next()
	}
}

func doStream(t *testing.T, r http.Handler, agentID, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/agents/"+agentID+"/runs/stream", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMiddleware_DisabledPassesThrough(t *testing.T) {
	f := newFakeRedis()
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: false, RPMLimit: 10}, f, nil)
	w := doStream(t, r, "a1", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (disabled)", w.Code)
	}
	if len(f.values) != 0 {
		t.Errorf("redis touched on disabled config: %v", f.values)
	}
}

func TestMiddleware_RPMBreach429(t *testing.T) {
	f := newFakeRedis()
	// Pre-seed the RPM counter at the limit so the next IncrRPM breaches.
	f.values["quota:a1:rpm:202606301234"] = 10
	m := &recordingMetrics{}
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 10}, f, m)
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", w.Code)
	}
	if !strings.Contains(w.Body.String(), "rpm_exceeded") {
		t.Errorf("body = %s, want rpm_exceeded", w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}
	if w.Header().Get("X-RateLimit-Limit-RPM") != "10" {
		t.Errorf("X-RateLimit-Limit-RPM = %q, want 10", w.Header().Get("X-RateLimit-Limit-RPM"))
	}
	if len(m.breaches) != 1 || m.breaches[0].dimension != "rpm" {
		t.Errorf("breaches = %+v, want [rpm]", m.breaches)
	}
}

func TestMiddleware_RPMPassWritesHeaders(t *testing.T) {
	f := newFakeRedis()
	m := &recordingMetrics{}
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 100, PerUserDailyLimit: 1000}, f, m)
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-RateLimit-Remaining-RPM") != "99" {
		t.Errorf("Remaining-RPM = %q, want 99", w.Header().Get("X-RateLimit-Remaining-RPM"))
	}
	if w.Header().Get("X-RateLimit-Reset-RPM") == "" {
		t.Error("X-RateLimit-Reset-RPM empty, want epoch")
	}
}

func TestMiddleware_UserDailyBreach429(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:user:token:tok-1:d:20260630"] = 5
	m := &recordingMetrics{}
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 1000, PerUserDailyLimit: 5}, f, m)
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", w.Code)
	}
	if !strings.Contains(w.Body.String(), "user_quota_exceeded") {
		t.Errorf("body = %s, want user_quota_exceeded", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"user_daily"`) {
		t.Errorf("body = %s, want dimension user_daily", w.Body.String())
	}
}

func TestMiddleware_SoftLimitNo429(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:rpm:202606301234"] = 10
	m := &recordingMetrics{}
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 10, SoftLimit: true}, f, m)
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (soft limit)", w.Code)
	}
	if len(m.breaches) != 1 || m.breaches[0].dimension != "rpm" {
		t.Errorf("breaches = %+v, want [rpm] (metric recorded)", m.breaches)
	}
}

func TestMiddleware_RedisErrorFailOpen(t *testing.T) {
	f := newFakeRedis()
	f.incrErr = errFakeRedisDown
	m := &recordingMetrics{}
	r, _ := mwTest(t, QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 10}, f, m)
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (fail-open)", w.Code)
	}
	if len(m.redisErrors) == 0 || m.redisErrors[0] != "incr_rpm" {
		t.Errorf("redisErrors = %v, want [incr_rpm]", m.redisErrors)
	}
	// IncrRPM errored before any write, so no token_preallocated was set.
	if len(f.values) != 0 {
		t.Errorf("values = %v, want empty", f.values)
	}
}

func TestMiddleware_StoreErrorFailOpen(t *testing.T) {
	f := newFakeRedis()
	m := &recordingMetrics{}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	store := &fakeStore{err: errFakeRedisDown}
	cache := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	counter := NewRedisCounter(f)
	r.POST("/api/v1/agents/:id/runs/stream",
		setBearer("tok-1"),
		QuotaMiddleware(MiddlewareDeps{
			Store: cache, Counter: counter, Config: DefaultConfig(), Metrics: m,
			NowFunc: func() time.Time { return fixedNow },
		}),
		func(c *gin.Context) { c.Status(http.StatusOK) })
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (store fail-open)", w.Code)
	}
	if len(m.redisErrors) == 0 || m.redisErrors[0] != "quota_load" {
		t.Errorf("redisErrors = %v, want [quota_load]", m.redisErrors)
	}
}

func TestMiddleware_TokenPreallocatedSet(t *testing.T) {
	f := newFakeRedis()
	m := &recordingMetrics{}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, TotalTokensLimit: 100000, TotalTokensWindow: WindowMonth}}
	cache := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	counter := NewRedisCounter(f)
	var gotPre int64
	var hasPre bool
	r.POST("/api/v1/agents/:id/runs/stream",
		setBearer("tok-1"),
		QuotaMiddleware(MiddlewareDeps{
			Store: cache, Counter: counter, Config: DefaultConfig(), Metrics: m,
			NowFunc: func() time.Time { return fixedNow },
		}),
		func(c *gin.Context) {
			v, ok := c.Get(CtxTokenPreallocated)
			gotPre, hasPre = v.(int64), ok
			c.Status(http.StatusOK)
		})
	w := doStream(t, r, "a1", `{"input":[{"role":"user","content":"hello world"}]}`)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if !hasPre {
		t.Fatal("CtxTokenPreallocated not set")
	}
	// estimate = default(1000) + len(body)/2, clamped to [500,10000].
	body := `{"input":[{"role":"user","content":"hello world"}]}`
	want := int64(1000 + len(body)/2)
	if gotPre != want {
		t.Errorf("preallocated = %d, want %d (body len %d)", gotPre, want, len(body))
	}
}

func TestMiddleware_TokenBreachRollsBack(t *testing.T) {
	f := newFakeRedis()
	// Pre-seed token counter at the limit; next IncrTokens (estimate ~1019) breaches.
	f.values["quota:a1:tokens:month"] = 100000
	m := &recordingMetrics{}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, TotalTokensLimit: 100000, TotalTokensWindow: WindowMonth}}
	cache := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	counter := NewRedisCounter(f)
	r.POST("/api/v1/agents/:id/runs/stream",
		setBearer("tok-1"),
		QuotaMiddleware(MiddlewareDeps{
			Store: cache, Counter: counter, Config: DefaultConfig(), Metrics: m,
			NowFunc: func() time.Time { return fixedNow },
		}),
		func(c *gin.Context) { c.Status(http.StatusOK) })
	w := doStream(t, r, "a1", `{"input":[{"role":"user","content":"hello"}]}`)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 tokens", w.Code)
	}
	if !strings.Contains(w.Body.String(), "tokens_exceeded") {
		t.Errorf("body = %s, want tokens_exceeded", w.Body.String())
	}
	// After rollback, the counter should be back at the limit (100000), not
	// 100000 + estimate.
	if got := f.values["quota:a1:tokens:month"]; got != 100000 {
		t.Errorf("tokens after rollback = %d, want 100000", got)
	}
}

func TestMiddleware_CallerUnknown403(t *testing.T) {
	f := newFakeRedis()
	m := &recordingMetrics{}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	store := &fakeStore{cfg: QuotaConfig{AgentID: "a1", Enabled: true, RPMLimit: 1000, PerUserDailyLimit: 1000}}
	cache := newQuotaCache(store, 8, time.Hour, func() time.Time { return fixedNow })
	counter := NewRedisCounter(f)
	// NOTE: no setBearer — no caller identity in context.
	r.POST("/api/v1/agents/:id/runs/stream",
		QuotaMiddleware(MiddlewareDeps{
			Store: cache, Counter: counter, Config: DefaultConfig(), Metrics: m,
			NowFunc: func() time.Time { return fixedNow },
		}),
		func(c *gin.Context) { c.Status(http.StatusOK) })
	w := doStream(t, r, "a1", `{}`)
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 caller_unknown", w.Code)
	}
	if !strings.Contains(w.Body.String(), "caller_unknown") {
		t.Errorf("body = %s, want caller_unknown", w.Body.String())
	}
}

var errFakeRedisDown = errFake("redis down")

type errFake string

func (e errFake) Error() string { return string(e) }
