package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
)

// --- fakes implementing the a2a store interfaces --------------------------

type fakeCardStore struct {
	card    a2a.AgentCardRow
	cardErr error
	updated string
	updCard json.RawMessage
	updErr  error
}

func (f *fakeCardStore) GetAgentByID(_ context.Context, _ string) (agent.AgentRow, error) {
	return agent.AgentRow{}, nil
}
func (f *fakeCardStore) ListAgentSkills(_ context.Context, _ string) ([]a2a.SkillRef, error) {
	return nil, nil
}
func (f *fakeCardStore) GetAgentForCard(_ context.Context, _ string) (a2a.AgentCardRow, error) {
	if f.cardErr != nil {
		return a2a.AgentCardRow{}, f.cardErr
	}
	return f.card, nil
}
func (f *fakeCardStore) UpdateAgentCard(_ context.Context, agentID string, card json.RawMessage) error {
	f.updated = agentID
	f.updCard = card
	return f.updErr
}

type fakeDiscoverStore struct {
	got    a2a.DiscoverFilter
	agents []a2a.DiscoveredAgent
}

func (f *fakeDiscoverStore) DiscoverAgents(_ context.Context, filter a2a.DiscoverFilter) ([]a2a.DiscoveredAgent, error) {
	f.got = filter
	return f.agents, nil
}

type fakeRunStore struct {
	created   a2a.A2ATask
	creatErr  error
	got       a2a.A2ATask
	getErr    error
	sessFound bool
}

func (f *fakeRunStore) CreateA2ARun(_ context.Context, in a2a.A2ATaskInput) (a2a.A2ATask, error) {
	if f.creatErr != nil {
		return a2a.A2ATask{}, f.creatErr
	}
	f.created = a2a.A2ATask{RunID: in.RunID, Status: "pending", AgentID: in.TargetAgentID}
	return f.created, nil
}
func (f *fakeRunStore) GetA2ATask(_ context.Context, _, _ string) (a2a.A2ATask, error) {
	return f.got, f.getErr
}
func (f *fakeRunStore) FindCallerRun(_ context.Context, _ string) (a2a.CallerRun, bool, error) {
	return a2a.CallerRun{}, false, nil
}
func (f *fakeRunStore) FindA2ASession(_ context.Context, _, _ string) (string, bool, error) {
	return "", f.sessFound, nil
}

type fakeServiceTokenVerifier struct {
	agentID string
	teamID  string
	err     error
}

func (f *fakeServiceTokenVerifier) VerifyToken(_ string) (string, string, error) {
	if f.err != nil {
		return "", "", f.err
	}
	return f.agentID, f.teamID, nil
}

// nilStore is a no-op run.Store for the Creator (NewRunID only needs idGen).
type nilStore struct{}

func (nilStore) CreateRun(context.Context, run.CreateRunInput) (run.RunResult, error) {
	return run.RunResult{}, nil
}
func (nilStore) GetRun(context.Context, string, string) (run.RunResult, error) {
	return run.RunResult{}, nil
}
func (nilStore) GetRunStatus(context.Context, string, string) (string, error) { return "", nil }
func (nilStore) GetRunAgentID(context.Context, string) (string, error)        { return "", nil }

// --- A2AAuth tests ---------------------------------------------------------

func newAuthRouter(deps AuthDeps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/probe", A2AAuth(deps), func(c *gin.Context) {
		c.JSON(200, gin.H{"caller": callerAgentID(c), "team": callerTeamID(c), "method": authMethod(c)})
	})
	return r
}

func TestA2AAuth_ServiceToken(t *testing.T) {
	deps := AuthDeps{ServiceToken: &fakeServiceTokenVerifier{agentID: "agent-A", teamID: "team-1"}}
	r := newAuthRouter(deps)
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/probe", strings.NewReader(`{}`))
	req.Header.Set("X-Service-Token", "svc")
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"agent-A"`) || !strings.Contains(w.Body.String(), `"service_token"`) {
		t.Errorf("body = %s", w.Body.String())
	}
}

func TestA2AAuth_ServiceTokenExpired(t *testing.T) {
	deps := AuthDeps{ServiceToken: &fakeServiceTokenVerifier{err: a2a.ErrServiceTokenExpired}}
	r := newAuthRouter(deps)
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/probe", strings.NewReader(`{}`))
	req.Header.Set("X-Service-Token", "svc")
	r.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if !strings.Contains(w.Body.String(), "service_token_expired") {
		t.Errorf("body = %s, want service_token_expired", w.Body.String())
	}
}

func TestA2AAuth_NoCredentials(t *testing.T) {
	deps := AuthDeps{}
	r := newAuthRouter(deps)
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/probe", strings.NewReader(`{}`))
	r.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// --- SendTask tests --------------------------------------------------------

func newSendHandler(t *testing.T, card *fakeCardStore, runs *fakeRunStore) *Handler {
	t.Helper()
	if card == nil {
		card = &fakeCardStore{card: a2a.AgentCardRow{
			AgentID: "agent-B", Visibility: "public", TeamID: "team-1", Status: "published",
			Card: json.RawMessage(`{"name":"B"}`),
		}}
	}
	if runs == nil {
		runs = &fakeRunStore{}
	}
	return NewHandler(HandlerConfig{
		CardStore:     card,
		DiscoverStore: &fakeDiscoverStore{},
		RunStore:      runs,
		Creator:       run.NewCreator(nilStore{}),
		Metrics:       a2a.NoopMetrics(),
	})
}

func sendRouter(h *Handler, callerTeam string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/a2a/tasks/send", func(c *gin.Context) {
		c.Set(CtxA2ACallerAgentID, "agent-A")
		if callerTeam != "" {
			c.Set(CtxA2ACallerTeamID, callerTeam)
		}
		c.Set(CtxA2AAuthMethod, "service_token")
		c.Next()
	}, h.SendTask)
	return r
}

func TestSendTask_PublicTarget(t *testing.T) {
	h := newSendHandler(t, nil, nil)
	r := sendRouter(h, "team-1")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"agent-B","message":"hi","wait_mode":true}`))
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	var resp sendTaskResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, w.Body.String())
	}
	if resp.TaskID == "" || resp.Status != "pending" {
		t.Errorf("resp = %+v", resp)
	}
	if !strings.HasPrefix(resp.SessionID, "a2a-session-") {
		t.Errorf("session_id = %q", resp.SessionID)
	}
}

func TestSendTask_PrivateCrossTeamRejected(t *testing.T) {
	card := &fakeCardStore{card: a2a.AgentCardRow{
		AgentID: "agent-B", Visibility: "private", TeamID: "team-B", Status: "published",
		Card: json.RawMessage(`{"name":"B"}`),
	}}
	h := newSendHandler(t, card, nil)
	r := sendRouter(h, "team-A")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"agent-B","message":"hi"}`))
	r.ServeHTTP(w, req)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "agent_not_visible") {
		t.Fatalf("status=%d body=%s, want 403 agent_not_visible", w.Code, w.Body.String())
	}
}

func TestSendTask_DisabledTarget(t *testing.T) {
	card := &fakeCardStore{card: a2a.AgentCardRow{
		AgentID: "agent-B", Visibility: "public", TeamID: "team-1", Status: "draft",
		Card: json.RawMessage(`{"name":"B"}`),
	}}
	h := newSendHandler(t, card, nil)
	r := sendRouter(h, "team-1")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"agent-B","message":"hi"}`))
	r.ServeHTTP(w, req)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "a2a_target_disabled") {
		t.Fatalf("status=%d body=%s, want 403 a2a_target_disabled", w.Code, w.Body.String())
	}
}

func TestSendTask_MissingFields(t *testing.T) {
	h := newSendHandler(t, nil, nil)
	r := sendRouter(h, "team-1")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"agent-B"}`))
	r.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestSendTask_SoftDeletedTarget(t *testing.T) {
	deleted := "2026-01-01T00:00:00Z"
	card := &fakeCardStore{card: a2a.AgentCardRow{
		AgentID: "agent-B", Visibility: "public", TeamID: "team-1", Status: "published",
		DeletedAt: &deleted,
	}}
	h := newSendHandler(t, card, nil)
	r := sendRouter(h, "team-1")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/send", strings.NewReader(`{"agent_id":"agent-B","message":"hi"}`))
	r.ServeHTTP(w, req)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "a2a_target_not_found") {
		t.Fatalf("status=%d body=%s, want 404 a2a_target_not_found", w.Code, w.Body.String())
	}
}

// --- GetTask tests ---------------------------------------------------------

func TestGetTask_Success(t *testing.T) {
	runs := &fakeRunStore{got: a2a.A2ATask{
		RunID: "run-1", Status: "success", Output: json.RawMessage(`{"content":"hi"}`), AgentID: "agent-B",
	}}
	h := newSendHandler(t, nil, runs)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/a2a/tasks/get", func(c *gin.Context) {
		c.Set(CtxA2ACallerAgentID, "agent-A")
		c.Next()
	}, h.GetTask)

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/get", strings.NewReader(`{"task_id":"run-1"}`))
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"success"`) || !strings.Contains(w.Body.String(), `"result"`) {
		t.Errorf("body = %s", w.Body.String())
	}
}

func TestGetTask_WrongCaller404(t *testing.T) {
	// fakeRunStore.GetA2ATask returns zero getErr=nil, so we simulate the 404 by
	// making the store return a2a.ErrA2ATargetNotFound (scoped miss).
	runs := &fakeRunStore{getErr: a2a.ErrA2ATargetNotFound}
	h := newSendHandler(t, nil, runs)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/a2a/tasks/get", func(c *gin.Context) {
		c.Set(CtxA2ACallerAgentID, "agent-A")
		c.Next()
	}, h.GetTask)
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/a2a/tasks/get", strings.NewReader(`{"task_id":"run-1"}`))
	r.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("status=%d, want 404", w.Code)
	}
}
