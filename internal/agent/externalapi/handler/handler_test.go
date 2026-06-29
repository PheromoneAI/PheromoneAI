package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	"github.com/agentmesh/agentmesh/internal/agent/run"
)

func init() { gin.SetMode(gin.TestMode) }

// testStore is an in-memory run.Store with injectable behavior for unit tests.
// statuss/runs are mutated by tests to simulate the worker writing a terminal
// state (or to leave the run pending for the timeout path).
type testStore struct {
	mu            sync.Mutex
	createdInputs []run.CreateRunInput
	runs          map[string]run.RunResult
	statuss       map[string]string
	createErr     error
	getErr        error
	statusErr     error
}

func newTestStore() *testStore {
	return &testStore{runs: map[string]run.RunResult{}, statuss: map[string]string{}}
}

// setRunStatus flips a run's status + result under the lock (used by tests to
// simulate the worker writing a terminal state from a goroutine).
func (s *testStore) setRunStatus(runID, status string, r run.RunResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.RunID = runID
	r.Status = status
	s.runs[runID] = r
	s.statuss[runID] = status
}

func (s *testStore) CreateRun(_ context.Context, in run.CreateRunInput) (run.RunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return run.RunResult{}, s.createErr
	}
	s.createdInputs = append(s.createdInputs, in)
	res := run.RunResult{RunID: in.RunID, AgentID: in.AgentID, ThreadID: in.ThreadID, Status: run.StatusPending}
	if res.RunID == "" {
		res.RunID = "run-test"
	}
	s.runs[res.RunID] = res
	s.statuss[res.RunID] = run.StatusPending
	return res, nil
}

func (s *testStore) GetRun(_ context.Context, _, runID string) (run.RunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return run.RunResult{}, s.getErr
	}
	if r, ok := s.runs[runID]; ok {
		return r, nil
	}
	return run.RunResult{}, run.ErrRunNotFound
}

func (s *testStore) GetRunStatus(_ context.Context, _, runID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.statusErr != nil {
		return "", s.statusErr
	}
	if st, ok := s.statuss[runID]; ok {
		return st, nil
	}
	return "", run.ErrRunNotFound
}

// newTestHandler builds a Handler with a fake store + deterministic ID gen +
// short timeouts so tests do not wait 30s/5m.
func newTestHandler(s *testStore) *Handler {
	creator := run.NewCreator(s, run.WithIDGen(func() (string, error) { return "test", nil }))
	return NewHandler(s, creator, HandlerConfig{
		StreamTimeout: 50 * time.Millisecond,
		WaitTimeout:   500 * time.Millisecond,
		PollInterval:  10 * time.Millisecond,
	})
}

// authedRouter mounts the handler with a shim that sets the credential context
// (simulating the Authenticator having admitted an agent_id). The :id path
// param is also set so routes match.
func authedRouter(h *Handler, agentID string) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(credentials.CtxAgentID, agentID)
		c.Set(credentials.CtxAuthMethod, "bearer")
		c.Next()
	})
	h.Register(g, func(c *gin.Context) { c.Next() })
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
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

func TestRunStream_EmptyInput(t *testing.T) {
	h := newTestHandler(newTestStore())
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/stream", `{"input":[]}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if code := errCode(t, w.Body.Bytes()); code != "empty_input" {
		t.Errorf("error code = %q, want empty_input", code)
	}
}

func TestRunStream_MissingRole(t *testing.T) {
	h := newTestHandler(newTestStore())
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/stream", `{"input":[{"role":"","content":"hi"}]}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestRunStream_InvalidThreadID(t *testing.T) {
	h := newTestHandler(newTestStore())
	r := authedRouter(h, "agent-1")
	long := strings.Repeat("x", 129)

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/stream", `{"input":[{"role":"user","content":"hi"}],"thread_id":"`+long+`"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if code := errCode(t, w.Body.Bytes()); code != "invalid_thread_id" {
		t.Errorf("error code = %q, want invalid_thread_id", code)
	}
}

func TestRunStream_PendingThenTimeout(t *testing.T) {
	store := newTestStore()
	h := newTestHandler(store)
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/stream", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: pending") {
		t.Errorf("body missing pending event:\n%s", body)
	}
	if !strings.Contains(body, `"run_id"`) {
		t.Errorf("body missing run_id in pending event:\n%s", body)
	}
	if !strings.Contains(body, "event: timeout") {
		t.Errorf("body missing timeout event:\n%s", body)
	}
	if !strings.Contains(body, "worker_not_implemented") {
		t.Errorf("body missing worker_not_implemented message:\n%s", body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if got := w.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("X-Accel-Buffering = %q, want no", got)
	}
	if len(store.createdInputs) != 1 {
		t.Errorf("created %d runs, want 1", len(store.createdInputs))
	}
}

func TestRunWait_TerminalSuccess(t *testing.T) {
	store := newTestStore()
	// Simulate the worker completing the run after the first poll: flip status
	// to success when GetRunStatus is first called.
	h := newTestHandler(store)
	r := authedRouter(h, "agent-1")

	// Pre-seed: the creator will assign RunID = "run-test" (deterministic gen).
	// After CreateRun writes pending, a goroutine flips it to success.
	go func() {
		time.Sleep(20 * time.Millisecond)
		store.setRunStatus("run-test", run.StatusSuccess, run.RunResult{
			AgentID: "agent-1", Output: json.RawMessage(`{"reply":"hello"}`), TotalTokens: 42,
		})
	}()

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/wait", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp runResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Status != run.StatusSuccess {
		t.Errorf("status = %q, want success", resp.Status)
	}
	if resp.TotalTokens != 42 {
		t.Errorf("total_tokens = %d, want 42", resp.TotalTokens)
	}
}

func TestRunWait_Timeout(t *testing.T) {
	store := newTestStore()
	// Leave the run pending so wait polls until its short timeout.
	h := newTestHandler(store)
	h.waitTimeout = 80 * time.Millisecond
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/wait", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w.Body.Bytes()); code != "run_timeout" {
		t.Errorf("error code = %q, want run_timeout", code)
	}
}

func TestRunWait_CreateError(t *testing.T) {
	store := newTestStore()
	store.createErr = errors.New("db down")
	h := newTestHandler(store)
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/wait", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestGetRun_Found(t *testing.T) {
	store := newTestStore()
	store.runs["run-1"] = run.RunResult{RunID: "run-1", AgentID: "agent-1", Status: run.StatusSuccess}
	store.statuss["run-1"] = run.StatusSuccess
	h := newTestHandler(store)
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodGet, "/api/v1/agents/agent-1/runs/run-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp runResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.RunID != "run-1" {
		t.Errorf("run_id = %q, want run-1", resp.RunID)
	}
}

func TestGetRun_NotFound(t *testing.T) {
	h := newTestHandler(newTestStore())
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodGet, "/api/v1/agents/agent-1/runs/missing", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if code := errCode(t, w.Body.Bytes()); code != "run_not_found" {
		t.Errorf("error code = %q, want run_not_found", code)
	}
}

// errCode extracts the "error" field from an httperr response body.
func errCode(t *testing.T, b []byte) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal body %q: %v", b, err)
	}
	c, _ := m["error"].(string)
	return c
}
