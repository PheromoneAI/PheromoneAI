package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"

	"github.com/gin-gonic/gin"
)

// fakeRBACStore satisfies rbac.Store: ResolveAgent returns a fixed agent_id.
type fakeRBACStore struct {
	agentID string
}

func (f *fakeRBACStore) GetTeamMemberRole(_ context.Context, _, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) IsTeamOwner(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}
func (f *fakeRBACStore) GetAgentMemberRole(_ context.Context, _, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) GetAgentTeamID(_ context.Context, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) ResolveAgent(_ context.Context, _ rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{AgentID: f.agentID}, nil
}

// fakeQuotaStore is an in-memory ratelimit.QuotaStore + HistoryStore.
type fakeQuotaStore struct {
	cfg     ratelimit.QuotaConfig
	history []ratelimit.HistoryPoint
	err     error
}

func (s *fakeQuotaStore) Get(_ context.Context, agentID string) (ratelimit.QuotaConfig, error) {
	if s.err != nil {
		return ratelimit.QuotaConfig{}, s.err
	}
	if s.cfg.AgentID == "" {
		return ratelimit.DefaultQuotaConfig(agentID), nil
	}
	return s.cfg, nil
}
func (s *fakeQuotaStore) Upsert(_ context.Context, q ratelimit.QuotaConfig) error {
	s.cfg = q
	return nil
}
func (s *fakeQuotaStore) Delete(_ context.Context, _ string) error {
	s.cfg = ratelimit.QuotaConfig{}
	return nil
}
func (s *fakeQuotaStore) QuotaHistory(_ context.Context, _ string, _ int) ([]ratelimit.HistoryPoint, error) {
	return s.history, nil
}

// newTestHandler builds a handler with fakes + a gin engine that resolves :name
// to agentID (no rbac middleware — handlers exercised directly).
func newTestHandler(t *testing.T, store *fakeQuotaStore, counter *ratelimit.RedisCounter, agentID string) (*Handler, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cache := ratelimit.NewQuotaCache(store)
	h := NewHandler(cache, store, store, counter, &rbac.RBAC{}, &fakeRBACStore{agentID: agentID})
	grp := r.Group("/api/agents/:name/quota")
	grp.GET("", h.getQuota)
	grp.PUT("", h.putQuota)
	grp.DELETE("", h.deleteQuota)
	grp.GET("/usage", h.getUsage)
	grp.GET("/history", h.getHistory)
	return h, r
}

func doReq(t *testing.T, r http.Handler, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestGetQuota_NoRowReturnsDefault(t *testing.T) {
	store := &fakeQuotaStore{}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp quotaResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Enabled != false {
		t.Errorf("Enabled = %v, want false (default)", resp.Enabled)
	}
	if resp.AgentID != "agent-1" {
		t.Errorf("AgentID = %q, want agent-1", resp.AgentID)
	}
}

func TestGetQuota_WithRow(t *testing.T) {
	store := &fakeQuotaStore{cfg: ratelimit.QuotaConfig{AgentID: "agent-1", Enabled: true, RPMLimit: 100, TotalTokensLimit: 50000, TotalTokensWindow: ratelimit.WindowMonth}}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp quotaResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.RPMLimit != 100 || resp.TotalTokensLimit != 50000 || !resp.Enabled {
		t.Errorf("resp = %+v, want rpm=100 tokens=50000 enabled=true", resp)
	}
}

func TestPutQuota_UpsertAndInvalidate(t *testing.T) {
	store := &fakeQuotaStore{}
	h, r := newTestHandler(t, store, nil, "agent-1")
	body := `{"enabled":true,"rpm_limit":60,"total_tokens_limit":100000,"total_tokens_window":"month","soft_limit":true}`
	w := doReq(t, r, http.MethodPut, "/api/agents/rewriter/quota", body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !store.cfg.Enabled || store.cfg.RPMLimit != 60 || store.cfg.TotalTokensLimit != 100000 || !store.cfg.SoftLimit {
		t.Errorf("stored cfg = %+v", store.cfg)
	}
	// Invalidate called — hard to assert on the cache directly, but the put must
	// not error and the stored config must reflect the body.
	_ = h
}

func TestPutQuota_InvalidWindow(t *testing.T) {
	store := &fakeQuotaStore{}
	_, r := newTestHandler(t, store, nil, "agent-1")
	body := `{"total_tokens_window":"century"}`
	w := doReq(t, r, http.MethodPut, "/api/agents/rewriter/quota", body)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 invalid_window", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid_window") {
		t.Errorf("body = %s, want invalid_window", w.Body.String())
	}
}

func TestDeleteQuota(t *testing.T) {
	store := &fakeQuotaStore{cfg: ratelimit.QuotaConfig{AgentID: "agent-1", Enabled: true, RPMLimit: 60}}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodDelete, "/api/agents/rewriter/quota", "")
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", w.Code)
	}
	if store.cfg.Enabled {
		t.Errorf("cfg not cleared: %+v", store.cfg)
	}
}

func TestGetHistory(t *testing.T) {
	store := &fakeQuotaStore{history: []ratelimit.HistoryPoint{
		{Day: time.Date(2026, 6, 29, 0, 0, 0, 0, time.UTC), Requests: 10, Tokens: 1000},
		{Day: time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC), Requests: 5, Tokens: 500},
	}}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota/history?days=7", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp historyResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Days != 7 || len(resp.Points) != 2 {
		t.Errorf("resp = %+v, want days=7 points=2", resp)
	}
}

func TestGetHistory_DefaultDays7(t *testing.T) {
	store := &fakeQuotaStore{}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota/history", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp historyResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Days != 7 {
		t.Errorf("Days = %d, want 7 (default)", resp.Days)
	}
}

func TestGetHistory_ClampsDays(t *testing.T) {
	store := &fakeQuotaStore{}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota/history?days=999", "")
	var resp historyResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Days != 90 {
		t.Errorf("Days = %d, want 90 (clamped)", resp.Days)
	}
}

func TestGetUsage(t *testing.T) {
	// Use a fake RedisCmds via the ratelimit package's fakeRedis? It's internal
	// to ratelimit; here we just pass a nil counter (handler tolerates nil) and
	// assert the shape.
	store := &fakeQuotaStore{cfg: ratelimit.QuotaConfig{AgentID: "agent-1", Enabled: true, TotalTokensWindow: ratelimit.WindowMonth}}
	_, r := newTestHandler(t, store, nil, "agent-1")
	w := doReq(t, r, http.MethodGet, "/api/agents/rewriter/quota/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp usageResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.AgentID != "agent-1" || resp.Window != "month" {
		t.Errorf("resp = %+v, want agent-1/month", resp)
	}
}

func TestResolveAgentID_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	store := &fakeQuotaStore{}
	cache := ratelimit.NewQuotaCache(store)
	notFound := &notFoundRBACStore{}
	h := NewHandler(cache, store, store, nil, &rbac.RBAC{}, notFound)
	r.GET("/api/agents/:name/quota", h.getQuota)
	w := doReq(t, r, http.MethodGet, "/api/agents/ghost/quota", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 agent_not_found", w.Code)
	}
}

// notFoundRBACStore makes ResolveAgent return ErrNotFound.
type notFoundRBACStore struct{ fakeRBACStore }

func (notFoundRBACStore) ResolveAgent(_ context.Context, _ rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{}, rbac.ErrNotFound
}
