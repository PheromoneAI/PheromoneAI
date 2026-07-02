package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// testStore callback-path state (add-async-mcp-callback). The maps are keyed
// by (thread_id, tool_call_id) for FindRunByToolCallID, and by run_id for
// GetInjectRunStatus. insertErr injects an InsertInjectRun error (e.g.
// ErrCallbackAlreadyInflight to simulate the unique-index race).
type testCallbackState struct {
	mu           sync.Mutex
	byToolCall   map[string]run.CallbackRunRef  // key: threadID+"\x00"+toolCallID
	statuss      map[string]run.InjectRunStatus // key: run_id
	inserted     []run.InjectRunInput           // records the last insert(s)
	insertErr    error
	findInflight map[string]bool // key: threadID+"\x00"+toolCallID — pretend inflight exists
	findSuccess  map[string]bool // key: threadID+"\x00"+toolCallID — pretend success exists
}

func newTestCallbackState() *testCallbackState {
	return &testCallbackState{
		byToolCall:   map[string]run.CallbackRunRef{},
		statuss:      map[string]run.InjectRunStatus{},
		findInflight: map[string]bool{},
		findSuccess:  map[string]bool{},
	}
}

func tcKey(threadID, toolCallID string) string { return threadID + "\x00" + toolCallID }

func (s *testCallbackState) FindRunByToolCallID(_ context.Context, threadID, toolCallID string, statuses []string) (run.CallbackRunRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := tcKey(threadID, toolCallID)
	for _, st := range statuses {
		if st == run.StatusPending || st == run.StatusRunning {
			if s.findInflight[k] {
				return run.CallbackRunRef{RunID: "inflight-run", Status: run.StatusRunning}, nil
			}
		}
		if st == run.StatusSuccess {
			if s.findSuccess[k] {
				return run.CallbackRunRef{RunID: "prior-run", Status: run.StatusSuccess}, nil
			}
		}
	}
	return run.CallbackRunRef{}, run.ErrRunNotFound
}

func (s *testCallbackState) InsertInjectRun(_ context.Context, in run.InjectRunInput) (run.RunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.insertErr != nil {
		return run.RunResult{}, s.insertErr
	}
	if in.RunID == "" {
		in.RunID = "run-inject-test"
	}
	s.inserted = append(s.inserted, in)
	res := run.RunResult{RunID: in.RunID, AgentID: in.AgentID, ThreadID: in.ThreadID, Status: run.StatusPending}
	// Only seed pending when no status was pre-set; a test may pre-seed a
	// terminal status (e.g. success) to drive the wait=true poll immediately.
	if _, ok := s.statuss[in.RunID]; !ok {
		s.statuss[in.RunID] = run.InjectRunStatus{Status: run.StatusPending}
	}
	return res, nil
}

func (s *testCallbackState) GetInjectRunStatus(_ context.Context, runID string) (run.InjectRunStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.statuss[runID]; ok {
		return st, nil
	}
	return run.InjectRunStatus{}, run.ErrRunNotFound
}

// compile-time: testCallbackState satisfies run.CallbackStore.
var _ run.CallbackStore = (*testCallbackState)(nil)

// testRefSigner builds a deterministic RefTokenSigner for handler unit tests.
func testRefSigner() *callback.RefTokenSigner {
	return callback.NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
}

// newCallbackHandler builds a Handler wired for the callback route: a testStore
// (run.Store for GetRunAgentID) + a testCallbackState (CallbackStore) + a real
// RefTokenSigner + a Creator whose callbackStore is the testCallbackState.
// idGen is deterministic so the inject run_id is predictable.
func newCallbackHandler(s *testStore, cb *testCallbackState) *Handler {
	creator := run.NewCreator(s, run.WithCallbackStore(cb), run.WithIDGen(func() (string, error) { return "inject1", nil }))
	return NewHandler(s, creator, HandlerConfig{
		CallbackStore:       cb,
		RefTokenSigner:      testRefSigner(),
		CallbackWaitTimeout: 5 * 1000 * 1000, // 5ms — short so wait tests do not hang
	})
}

// callbackRouterReal mounts only the callback route on a bare gin engine (no
// Authenticator, matching RegisterCallback).
func callbackRouterReal(h *Handler) *gin.Engine {
	r := gin.New()
	h.RegisterCallback(r.Group(""), nil)
	return r
}

func signRefToken(t *testing.T, claims callback.RefClaims) string {
	t.Helper()
	tok, err := testRefSigner().Sign(claims, callback.RefTokenTTL)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return tok
}

// doCallback issues POST /api/v1/callbacks/mcp/{thread}/{run}?ref_token=...&wait=...
// via the shared doJSON helper (path may carry a query string).
func doCallback(t *testing.T, r http.Handler, threadID, runID, refToken, body string, wait bool) *httptest.ResponseRecorder {
	t.Helper()
	path := "/api/v1/callbacks/mcp/" + threadID + "/" + runID + "?ref_token=" + refToken
	if wait {
		path += "&wait=true"
	}
	return doJSON(t, r, http.MethodPost, path, body)
}

// Scenario: valid callback, no inflight, no prior success → 202 + inject_run_id,
// inject run written at priority=10 with external_event input + metadata.source.
func TestCallback_ValidAccepted(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1", MCPServer: "audit-svc", ToolName: "audit_publish"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{"approved":true}`, false)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	var b callbackResponse
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.InjectRunID != "run-inject1" {
		t.Errorf("inject_run_id = %q, want run-inject1", b.InjectRunID)
	}
	if len(cb.inserted) != 1 {
		t.Fatalf("inserted %d runs, want 1", len(cb.inserted))
	}
	in := cb.inserted[0]
	if in.Priority != 10 {
		t.Errorf("priority = %d, want 10", in.Priority)
	}
	if in.AgentID != "agent-A" {
		t.Errorf("agent_id = %q, want agent-A", in.AgentID)
	}
	if !strings.Contains(string(in.InputJSON), "external_event tool_call_id") {
		t.Errorf("input missing external_event tag: %s", in.InputJSON)
	}
	var meta map[string]any
	if err := json.Unmarshal(in.MetadataJSON, &meta); err != nil {
		t.Fatalf("metadata unmarshal: %v", err)
	}
	if meta["source"] != "external_event" {
		t.Errorf("metadata.source = %v, want external_event", meta["source"])
	}
	if meta["tool_call_id"] != "tc-1" {
		t.Errorf("metadata.tool_call_id = %v, want tc-1", meta["tool_call_id"])
	}
}

// Scenario: expired ref_token → 401 ref_token_expired.
func TestCallback_ExpiredToken(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok, _ := testRefSigner().Sign(callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1"}, -1) // expired
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, false)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ref_token_expired") {
		t.Errorf("body missing ref_token_expired: %s", w.Body.String())
	}
}

// Scenario: tampered ref_token → 401 ref_token_invalid.
func TestCallback_InvalidToken(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	w := doCallback(t, r, "th-1", "run-orig", "garbage.token.here", `{}`, false)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ref_token_invalid") {
		t.Errorf("body missing ref_token_invalid: %s", w.Body.String())
	}
}

// Scenario: ref_token thread_id ≠ URL thread_id → 400 ref_token_mismatch.
func TestCallback_Mismatch(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-OTHER", RunID: "run-orig", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, false) // URL has th-1, token has th-OTHER
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ref_token_mismatch") {
		t.Errorf("body missing ref_token_mismatch: %s", w.Body.String())
	}
}

// Scenario: inflight run for this tool_call → 409 callback_already_inflight.
func TestCallback_InflightConflict(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	cb.findInflight[tcKey("th-1", "tc-1")] = true
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, false)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "callback_already_inflight") {
		t.Errorf("body missing callback_already_inflight: %s", w.Body.String())
	}
	if len(cb.inserted) != 0 {
		t.Errorf("inserted %d runs on inflight, want 0", len(cb.inserted))
	}
}

// Scenario: prior successful run for this tool_call → 200 already_processed.
func TestCallback_AlreadyProcessed(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	cb.findSuccess[tcKey("th-1", "tc-1")] = true
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, false)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "already_processed") {
		t.Errorf("body missing already_processed: %s", w.Body.String())
	}
	if len(cb.inserted) != 0 {
		t.Errorf("inserted %d runs on already_processed, want 0", len(cb.inserted))
	}
}

// Scenario: original run not found → 404 callback_target_thread_not_found.
func TestCallback_TargetRunNotFound(t *testing.T) {
	store := newTestStore() // no runs
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-missing", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-missing", tok, `{}`, false)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "callback_target_thread_not_found") {
		t.Errorf("body missing callback_target_thread_not_found: %s", w.Body.String())
	}
}

// Scenario: wait=true, inject run reaches success on poll → 200 + output.
func TestCallback_WaitSuccess(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	// Pre-seed: InsertInjectRun writes a pending row; flip it to success before
	// the poll reads by pre-seeding the inject run_id the deterministic idGen
	// produces.
	cb.statuss["run-inject1"] = run.InjectRunStatus{Status: run.StatusSuccess, Output: []byte(`{"content":"done"}`)}

	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "done") {
		t.Errorf("body missing output: %s", w.Body.String())
	}
}

// Scenario: wait=true, inject run never reaches terminal → 504 callback_wait_timeout.
func TestCallback_WaitTimeout(t *testing.T) {
	store := newTestStore()
	store.runs["run-orig"] = run.RunResult{RunID: "run-orig", AgentID: "agent-A"}
	cb := newTestCallbackState()
	h := newCallbackHandler(store, cb)
	r := callbackRouterReal(h)

	// The inject run stays pending (InsertInjectRun seeds pending; never flipped).
	tok := signRefToken(t, callback.RefClaims{ThreadID: "th-1", RunID: "run-orig", ToolCallID: "tc-1"})
	w := doCallback(t, r, "th-1", "run-orig", tok, `{}`, true)
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "callback_wait_timeout") {
		t.Errorf("body missing callback_wait_timeout: %s", w.Body.String())
	}
}
