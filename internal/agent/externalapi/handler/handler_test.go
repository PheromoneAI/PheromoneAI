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

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

func init() { gin.SetMode(gin.TestMode) }

// testStore is an in-memory run.Store with injectable behavior for unit tests.
// statuss/runs are mutated by tests to simulate the worker writing a terminal
// state (or to leave the run pending for the timeout path). It also satisfies
// run.CancelStore for the cancel-path unit tests.
type testStore struct {
	mu            sync.Mutex
	createdInputs []run.CreateRunInput
	runs          map[string]run.RunResult
	statuss       map[string]string
	createErr     error
	getErr        error
	statusErr     error
	// cancelErr injects an error from MarkRunInterrupted (other than the
	// not-found/terminal disambiguation, which the statuss map drives).
	cancelErr error
	// abortAction records the last action passed to MarkRunInterrupted.
	abortAction string
}

func newTestStore() *testStore {
	return &testStore{runs: map[string]run.RunResult{}, statuss: map[string]string{}}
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

// GetRunAgentID resolves a run to its agent (unscoped). testStore stores runs
// keyed by runID with the AgentID populated, so this is a plain lookup.
func (s *testStore) GetRunAgentID(_ context.Context, runID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.runs[runID]; ok {
		return r.AgentID, nil
	}
	return "", run.ErrRunNotFound
}

// MarkRunInterrupted simulates the SQL: a pending/running run flips to
// 'interrupted' (statuss map updated); any other status (or missing) returns
// ErrRunNotFound so the caller reads GetRunStatusByID to disambiguate.
func (s *testStore) MarkRunInterrupted(_ context.Context, runID, action string) (run.RunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelErr != nil {
		return run.RunResult{}, s.cancelErr
	}
	st, ok := s.statuss[runID]
	if !ok {
		return run.RunResult{}, run.ErrRunNotFound
	}
	if st != run.StatusPending && st != run.StatusRunning {
		return run.RunResult{}, run.ErrRunNotFound
	}
	s.statuss[runID] = run.StatusInterrupted
	s.abortAction = action
	r := s.runs[runID]
	r.Status = run.StatusInterrupted
	s.runs[runID] = r
	return r, nil
}

// GetRunStatusByID reads the bare status (unscoped) for the cancel-path
// disambiguation after a 0-row mark.
func (s *testStore) GetRunStatusByID(_ context.Context, runID string) (string, error) {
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

// CheckRunOwner confirms the run belongs to agentID. testStore keys runs by
// runID with AgentID populated.
func (s *testStore) CheckRunOwner(_ context.Context, runID, agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[runID]
	if !ok || r.AgentID != agentID {
		return run.ErrRunNotFound
	}
	return nil
}

// newTestHandler builds a Handler with a fake store + deterministic ID gen +
// a memory-backend Subscriber (so stream/wait forward real events) + short
// timeouts so tests do not wait 30s/5m.
func newTestHandler(s *testStore) *Handler {
	return newTestHandlerWithSub(s, streambridge.NewMemoryBackend())
}

// fakePublisher records PublishCancel calls and optionally injects an error.
// cancel unit tests assert the cancel signal was published (or that a publish
// failure does not break the 202 response — publish is best-effort).
type fakePublisher struct {
	mu      sync.Mutex
	cancels []string
	pubErr  error
}

func (p *fakePublisher) Publish(_ context.Context, _, _ string, _ []byte) error { return nil }
func (p *fakePublisher) PublishEnd(_ context.Context, _ string, _ []byte) error { return nil }
func (p *fakePublisher) PublishCancel(_ context.Context, runID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancels = append(p.cancels, runID)
	return p.pubErr
}
func (p *fakePublisher) PublishStatus(_ context.Context, _, _ string) error { return nil }
func (p *fakePublisher) Close() error                                       { return nil }

func (p *fakePublisher) cancelCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.cancels)
}

// newTestHandlerWithSub lets a test pass its own Subscriber (it can publish to
// it to drive the stream/wait loops).
func newTestHandlerWithSub(s *testStore, sub streambridge.Subscriber) *Handler {
	creator := run.NewCreator(s, run.WithIDGen(func() (string, error) { return "test", nil }))
	return NewHandler(s, creator, HandlerConfig{
		Subscriber:   sub,
		CancelStore:  s,
		Publisher:    &fakePublisher{},
		WaitTimeout:  500 * time.Millisecond,
		HeartbeatGap: 50 * time.Millisecond,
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
	h.Register(g, func(c *gin.Context) { c.Next() }, nil)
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

func TestRunStream_PendingThenEventsAndEnd(t *testing.T) {
	store := newTestStore()
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	// Drive the run: publish a token then end (in a goroutine so ServeSSE's
	// Subscribe is registered first; the memory backend buffers either way).
	go func() {
		ctx := context.Background()
		_ = mb.Publish(ctx, "run-test", streambridge.EventTypeToken, []byte(`{"delta":"hi"}`))
		_ = mb.PublishEnd(ctx, "run-test", []byte(`{"status":"success"}`))
	}()
	h := newTestHandlerWithSub(store, mb)
	r := authedRouter(h, "agent-1")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-1/runs/stream", `{"input":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: pending") {
		t.Errorf("body missing pending event:\n%s", body)
	}
	if !strings.Contains(body, `"run_id"`) {
		t.Errorf("body missing run_id in pending event:\n%s", body)
	}
	if !strings.Contains(body, "event: token") {
		t.Errorf("body missing forwarded token event:\n%s", body)
	}
	if !strings.Contains(body, "event: end") {
		t.Errorf("body missing end event:\n%s", body)
	}
	if strings.Contains(body, "event: timeout") {
		t.Errorf("body must not emit timeout in real impl:\n%s", body)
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

func TestRunStream_EventLogExpired410(t *testing.T) {
	store := newTestStore()
	mb := streambridge.NewMemoryBackend() // run-test never published → expired
	t.Cleanup(func() { _ = mb.Close() })
	h := newTestHandlerWithSub(store, mb)
	r := authedRouter(h, "agent-1")

	// Create the run first (so Last-Event-ID resume is attempted against a run
	// whose Stream does not exist). We POST with a Last-Event-ID header.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/agents/agent-1/runs/stream", strings.NewReader(`{"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Last-Event-ID", "0-5")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w.Body.Bytes()); code != "event_log_expired" {
		t.Errorf("error code = %q, want event_log_expired", code)
	}
}

func TestRunWait_TerminalSuccess(t *testing.T) {
	store := newTestStore()
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	h := newTestHandlerWithSub(store, mb)
	r := authedRouter(h, "agent-1")

	// The creator assigns RunID = "run-test". Publish the end event after the
	// wait loop has subscribed.
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = mb.PublishEnd(context.Background(), "run-test", mustJSON(t, map[string]any{
			"status":       "success",
			"output":       json.RawMessage(`{"reply":"hello"}`),
			"total_tokens": 42,
		}))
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
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	// Leave the run pending (no end event) so wait hits its short timeout.
	h := newTestHandlerWithSub(store, mb)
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

// mustJSON marshals v or fails the test.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}
