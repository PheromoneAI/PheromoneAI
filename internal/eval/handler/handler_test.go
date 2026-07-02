package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"

	"github.com/gin-gonic/gin"
)

// fakeRBACStore satisfies rbac.Store for handler tests: ResolveAgent returns a
// fixed agent_id; everything else denies.
type fakeRBACStore struct {
	agentID string
}

func (f *fakeRBACStore) GetTeamMemberRole(_ context.Context, _, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) IsTeamOwner(_ context.Context, _, _ string) (bool, error) { return false, nil }
func (f *fakeRBACStore) GetAgentMemberRole(_ context.Context, _, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) GetAgentTeamID(_ context.Context, _ string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) ResolveAgent(_ context.Context, _ rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{AgentID: f.agentID}, nil
}

// newTestHandler builds a handler with fakes + a gin engine that resolves :name
// to agentID via the fake rbacStore (no JWT/rbac middleware — tested directly).
func newTestHandler(t *testing.T, store *fakeStore, agentID string) (*Handler, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewHandler(store, &rbac.RBAC{}, &fakeRBACStore{agentID: agentID}, nil, HandlerConfig{Launcher: &fakeLauncher{}})
	// Mount routes directly (no rbac middleware) so tests exercise handlers.
	evalGroup := r.Group("/api/agents/:name/eval")
	evalGroup.GET("/scenarios", h.listScenarios)
	evalGroup.POST("/scenarios", h.createScenario)
	evalGroup.GET("/scenarios/:sid", h.getScenario)
	evalGroup.PUT("/scenarios/:sid", h.updateScenario)
	evalGroup.DELETE("/scenarios/:sid", h.deleteScenario)
	evalGroup.POST("/scenarios/:sid/duplicate", h.duplicateScenario)
	evalGroup.POST("/scenarios/:sid/runs", h.startEvalRun)
	evalGroup.GET("/runs", h.listEvalRuns)
	evalGroup.GET("/runs/:rid", h.getEvalRun)
	evalGroup.POST("/runs/:rid/cancel", h.cancelEvalRun)
	evalGroup.GET("/runs/:rid/events", h.evalRunEvents)
	evalGroup.GET("/runs/:rid/export", h.exportEvalRun)
	evalGroup.GET("/runs/:rid/report", h.reportEvalRun)
	evalGroup.POST("/runs/:rid/share", h.createShareLink)
	evalGroup.POST("/compare", h.compareEvalRuns)
	evalGroup.GET("/compare/:cid", h.getComparison)
	r.GET("/share/eval/:token", h.getShareLink)
	return h, r
}

func doJSON(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reqBody *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reqBody = strings.NewReader(string(b))
	} else {
		reqBody = strings.NewReader("")
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCreateScenario_RejectsUnknownAssertionType(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/scenarios", scenarioRequest{
		Name: "s", Steps: []eval.StepDef{{Order: 0, UserMessage: "hi", Assertions: []eval.Assertion{{Type: "bogus"}}}},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (unknown assertion type); body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "invalid_assertion_type") {
		t.Fatalf("body = %s, want invalid_assertion_type", w.Body.String())
	}
}

func TestCreateScenario_RejectsNoSteps(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/scenarios", scenarioRequest{Name: "s"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (no steps)", w.Code)
	}
}

func TestCreateScenario_CreatesAndReturns201(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/scenarios", scenarioRequest{
		Name: "s1",
		Steps: []eval.StepDef{{Order: 0, UserMessage: "hi", Assertions: []eval.Assertion{
			{Type: eval.AssertTextContains, Config: map[string]any{"text": "x"}},
		}}},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var got eval.ScenarioDTO
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.AgentID != "agent-1" {
		t.Fatalf("agent_id = %q, want agent-1", got.AgentID)
	}
	if !strings.HasPrefix(got.ScenarioID, "scn-") {
		t.Fatalf("scenario_id = %q, want scn- prefix", got.ScenarioID)
	}
}

func TestStartEvalRun_CreatesRunAndLaunches(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	// Seed a scenario owned by agent-1.
	store.scenarios["scn-1"] = eval.ScenarioDTO{ScenarioID: "scn-1", AgentID: "agent-1", Name: "s",
		Steps:   []eval.StepDef{{Order: 0, UserMessage: "hi"}},
		VarSets: []map[string]any{{"x": 1}, {"x": 2}},
	}
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/scenarios/scn-1/runs", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		EvalRunID string `json:"eval_run_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.EvalRunID == "" {
		t.Fatal("missing eval_run_id")
	}
	run, _ := store.GetEvalRun(context.Background(), resp.EvalRunID)
	if run.TotalTestCases != 2 {
		t.Fatalf("total_test_cases = %d, want 2", run.TotalTestCases)
	}
	// 2 test cases × 1 step = 2 placeholder step results + 2 results.
	results, _ := store.GetEvalRunResults(context.Background(), resp.EvalRunID)
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
}

func TestStartEvalRun_RejectsCrossAgentScenario(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	store.scenarios["scn-1"] = eval.ScenarioDTO{ScenarioID: "scn-1", AgentID: "agent-OTHER", Name: "s",
		Steps: []eval.StepDef{{Order: 0, UserMessage: "hi"}}}
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/scenarios/scn-1/runs", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (cross-agent)", w.Code)
	}
}

func TestGetShareLink_ExpiredReturns410(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	store.shareLinks["tok"] = eval.ShareLinkDTO{ShareToken: "tok", EvalRunID: "er-1", ExpiresAt: mustParseTime("2020-01-01T00:00:00Z")}
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/share/eval/tok", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410 (expired)", w.Code)
	}
}

func TestGetShareLink_PasswordRequired(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	hash, _ := eval.HashSharePassword("s3cret")
	store.shareLinks["tok"] = eval.ShareLinkDTO{ShareToken: "tok", EvalRunID: "er-1", ExpiresAt: farFuture(), RequirePassword: true, PasswordHash: hash}
	store.runs["er-1"] = &eval.EvalRunDTO{EvalRunID: "er-1", AgentID: "agent-1", Status: eval.RunStatusCompleted}

	// No password header → 401.
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/share/eval/tok", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no password: status = %d, want 401", w.Code)
	}
	// Wrong password → 401.
	req = httptest.NewRequestWithContext(context.Background(), "GET", "/share/eval/tok", nil)
	req.Header.Set("X-Share-Password", "wrong")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: status = %d, want 401", w.Code)
	}
	// Correct password → 200.
	req = httptest.NewRequestWithContext(context.Background(), "GET", "/share/eval/tok", nil)
	req.Header.Set("X-Share-Password", "s3cret")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("correct password: status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestGetShareLink_InvalidTokenReturns401(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/share/eval/nope", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (invalid token)", w.Code)
	}
}

func TestCompareEvalRuns_ReturnsSuggestion(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	store.runs["er-a"] = &eval.EvalRunDTO{EvalRunID: "er-a", AgentID: "agent-1", PassedTestCases: 9, FailedTestCases: 1, TotalTestCases: 10, PassedSteps: 9, FailedSteps: 1}
	store.runs["er-b"] = &eval.EvalRunDTO{EvalRunID: "er-b", AgentID: "agent-1", PassedTestCases: 7, FailedTestCases: 3, TotalTestCases: 10, PassedSteps: 7, FailedSteps: 3}
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/compare", compareRequest{RunIDA: "er-a", RunIDB: "er-b"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp eval.Comparison
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Suggestion != eval.SuggestionNotRecommended {
		t.Fatalf("suggestion = %q, want not_recommended (B dropped >10%%)", resp.Suggestion)
	}
	if resp.ID == "" {
		t.Fatal("comparison_id empty")
	}
}

func TestGetComparison_ReturnsCached(t *testing.T) {
	store := newFakeStore()
	h, r := newTestHandler(t, store, "agent-1")
	comp := eval.Compare(eval.RunSummary{PassRate: 0.8}, eval.RunSummary{PassRate: 0.85}, nil)
	h.cache.Put(comp)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/agents/myagent/eval/compare/"+comp.ID, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
}

func TestGetComparison_ExpiredReturns404(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/agents/myagent/eval/compare/cmp-missing", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestEvalRunEvents_TerminalRunEmitsCompletedAndCloses(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	store.runs["er-1"] = &eval.EvalRunDTO{EvalRunID: "er-1", AgentID: "agent-1", Status: eval.RunStatusCompleted, PassedTestCases: 2, TotalTestCases: 2}
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/agents/myagent/eval/runs/er-1/events", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), "event: completed") {
		t.Fatalf("body should contain 'event: completed', got: %s", w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", w.Header().Get("Content-Type"))
	}
}

func TestCancelEvalRun_AlreadyTerminalReturns409(t *testing.T) {
	store := newFakeStore()
	_, r := newTestHandler(t, store, "agent-1")
	store.runs["er-1"] = &eval.EvalRunDTO{EvalRunID: "er-1", AgentID: "agent-1", Status: eval.RunStatusCompleted}
	w := doJSON(t, r, "POST", "/api/agents/myagent/eval/runs/er-1/cancel", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (already terminal)", w.Code)
	}
}

func mustParseTime(s string) (t time.Time) {
	t, _ = time.Parse(time.RFC3339, s)
	return
}

func farFuture() time.Time {
	return time.Now().Add(30 * 24 * time.Hour)
}
