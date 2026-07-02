//go:build integration

package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// signCallbackToken signs a ref_token with the extEnv's shared signer.
func signCallbackToken(t *testing.T, e *extEnv, claims callback.RefClaims) string {
	t.Helper()
	tok, err := e.refTokenSigner.Sign(claims, callback.RefTokenTTL)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return tok
}

// insertOriginalRun inserts a runs row owned by agentID in the given status,
// simulating the worker having processed the original (async-triggering) run.
// The original run does NOT carry tool_call_id in its metadata — that key is
// only on inject runs (the dedup lookup keys on it, so an original run must not
// match). The original run's metadata is plain source=api.
func insertOriginalRun(t *testing.T, e *extEnv, runID, threadID, agentID, status string) {
	t.Helper()
	metaJSON, _ := json.Marshal(map[string]any{"source": "api"})
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status)
		 VALUES ($1, $2, $3, 'api', '[]'::jsonb, $4::jsonb, $5)`,
		runID, threadID, agentID, metaJSON, status); err != nil {
		t.Fatalf("insert original run: %v", err)
	}
}

// injectRunMeta reads a runs row's metadata_json + priority by run_id.
func injectRunMeta(t *testing.T, e *extEnv, runID string) (priority int32, meta map[string]any, input []byte) {
	t.Helper()
	var (
		pri int32
		mb  []byte
		ib  []byte
	)
	if err := e.pool.QueryRow(context.Background(),
		`SELECT priority, metadata_json, input FROM runs WHERE run_id=$1`, runID).Scan(&pri, &mb, &ib); err != nil {
		t.Fatalf("read inject run %s: %v", runID, err)
	}
	_ = json.Unmarshal(mb, &meta)
	return pri, meta, ib
}

// postCallback issues POST /api/v1/callbacks/mcp/{thread}/{run}?ref_token=...&wait=...
func postCallback(e *extEnv, threadID, runID, refToken, body string, wait bool) *httptest.ResponseRecorder {
	path := "/api/v1/callbacks/mcp/" + threadID + "/" + runID + "?ref_token=" + refToken
	if wait {
		path += "&wait=true"
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r := e.extRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// Scenario: valid callback for a finished original run → 202 + inject run at
// priority=10 with external_event input + metadata.source=external_event.
func TestCallback_ValidAcceptedInjectRun(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb1")
	insertOriginalRun(t, e, "run-orig-1", "th-cb1", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb1", RunID: "run-orig-1", ToolCallID: "tc-1", MCPServer: "audit-svc", ToolName: "audit_publish"})
	w := postCallback(e, "th-cb1", "run-orig-1", tok, `{"approved":true}`, false)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	var b struct {
		InjectRunID string `json:"inject_run_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.InjectRunID == "" {
		t.Fatal("inject_run_id empty")
	}
	pri, meta, input := injectRunMeta(t, e, b.InjectRunID)
	if pri != 10 {
		t.Errorf("priority = %d, want 10", pri)
	}
	if meta["source"] != "external_event" {
		t.Errorf("metadata.source = %v, want external_event", meta["source"])
	}
	if meta["tool_call_id"] != "tc-1" {
		t.Errorf("metadata.tool_call_id = %v, want tc-1", meta["tool_call_id"])
	}
	if !strings.Contains(string(input), "external_event tool_call_id") {
		t.Errorf("input missing external_event tag: %s", input)
	}
	if meta["callback_run_id"] != "run-orig-1" {
		t.Errorf("metadata.callback_run_id = %v, want run-orig-1", meta["callback_run_id"])
	}
}

// Scenario: duplicate callback while the inject run is still pending → 409
// callback_already_inflight; exactly one inject row.
func TestCallback_DuplicateInflightConflict(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb2")
	insertOriginalRun(t, e, "run-orig-2", "th-cb2", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb2", RunID: "run-orig-2", ToolCallID: "tc-2"})
	w1 := postCallback(e, "th-cb2", "run-orig-2", tok, `{}`, false)
	if w1.Code != http.StatusAccepted {
		t.Fatalf("first: status = %d, want 202; body=%s", w1.Code, w1.Body.String())
	}
	w2 := postCallback(e, "th-cb2", "run-orig-2", tok, `{}`, false)
	if w2.Code != http.StatusConflict {
		t.Fatalf("second: status = %d, want 409; body=%s", w2.Code, w2.Body.String())
	}
	if !strings.Contains(w2.Body.String(), "callback_already_inflight") {
		t.Errorf("body missing callback_already_inflight: %s", w2.Body.String())
	}
	// Exactly one inject row for tc-2 (plus the original run).
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND metadata_json->>'source'='external_event'`,
		"th-cb2", "tc-2").Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Errorf("inject rows = %d, want 1", n)
	}
}

// Scenario: callback after the inject run already succeeded → 200
// already_processed, no new run.
func TestCallback_AlreadyProcessed(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb3")
	insertOriginalRun(t, e, "run-orig-3", "th-cb3", e.agentID, "success")
	// First callback creates the inject run.
	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb3", RunID: "run-orig-3", ToolCallID: "tc-3"})
	w1 := postCallback(e, "th-cb3", "run-orig-3", tok, `{}`, false)
	if w1.Code != http.StatusAccepted {
		t.Fatalf("first: status = %d, want 202", w1.Code)
	}
	var b struct {
		InjectRunID string `json:"inject_run_id"`
	}
	json.Unmarshal(w1.Body.Bytes(), &b)
	// Simulate the worker completing the inject run.
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE runs SET status='success', output='{"content":"done"}'::jsonb WHERE run_id=$1`, b.InjectRunID); err != nil {
		t.Fatalf("complete inject run: %v", err)
	}
	// Second callback → 200 already_processed, no new run.
	w2 := postCallback(e, "th-cb3", "run-orig-3", tok, `{}`, false)
	if w2.Code != http.StatusOK {
		t.Fatalf("second: status = %d, want 200; body=%s", w2.Code, w2.Body.String())
	}
	if !strings.Contains(w2.Body.String(), "already_processed") {
		t.Errorf("body missing already_processed: %s", w2.Body.String())
	}
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND metadata_json->>'source'='external_event'`,
		"th-cb3", "tc-3").Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Errorf("inject rows after already_processed = %d, want 1", n)
	}
}

// Scenario: wait=true, inject run reaches success → 200 + output.
func TestCallback_WaitSuccess(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb4")
	insertOriginalRun(t, e, "run-orig-4", "th-cb4", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb4", RunID: "run-orig-4", ToolCallID: "tc-4"})
	// Fire the callback; in parallel, simulate the worker completing the inject
	// run shortly after it is inserted.
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		// Poll for the inject row, then complete it.
		for i := 0; i < 50; i++ {
			var injectID string
			if err := e.pool.QueryRow(context.Background(),
				`SELECT run_id FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND metadata_json->>'source'='external_event'`,
				"th-cb4", "tc-4").Scan(&injectID); err == nil && injectID != "" {
				if _, err := e.pool.Exec(context.Background(),
					`UPDATE runs SET status='success', output='{"content":"approved"}'::jsonb WHERE run_id=$1 AND status='pending'`, injectID); err == nil {
					break
				}
			}
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/callbacks/mcp/th-cb4/run-orig-4?ref_token="+tok+"&wait=true", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	close(done)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "approved") {
		t.Errorf("body missing output: %s", w.Body.String())
	}
}

// Scenario: wait=true, inject run never completes → 504 callback_wait_timeout;
// the inject row remains pending (not cancelled).
func TestCallback_WaitTimeout(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb5")
	insertOriginalRun(t, e, "run-orig-5", "th-cb5", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb5", RunID: "run-orig-5", ToolCallID: "tc-5"})
	w := postCallback(e, "th-cb5", "run-orig-5", tok, `{}`, true)
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "callback_wait_timeout") {
		t.Errorf("body missing callback_wait_timeout: %s", w.Body.String())
	}
	// The inject row is still pending (the worker keeps it).
	var status string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT status FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND metadata_json->>'source'='external_event'`,
		"th-cb5", "tc-5").Scan(&status); err != nil {
		t.Fatalf("read inject row: %v", err)
	}
	if status != "pending" {
		t.Errorf("inject status = %q, want pending", status)
	}
}

// Scenario: ref_token thread_id ≠ URL thread_id → 400 ref_token_mismatch.
func TestCallback_Mismatch(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb6")
	insertOriginalRun(t, e, "run-orig-6", "th-cb6", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-OTHER", RunID: "run-orig-6", ToolCallID: "tc-6"})
	w := postCallback(e, "th-cb6", "run-orig-6", tok, `{}`, false) // URL th-cb6, token th-OTHER
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ref_token_mismatch") {
		t.Errorf("body missing ref_token_mismatch: %s", w.Body.String())
	}
}

// Scenario: original run does not exist → 404 callback_target_thread_not_found.
func TestCallback_TargetRunNotFound(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb7")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-missing", RunID: "run-missing", ToolCallID: "tc-7"})
	w := postCallback(e, "th-missing", "run-missing", tok, `{}`, false)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "callback_target_thread_not_found") {
		t.Errorf("body missing callback_target_thread_not_found: %s", w.Body.String())
	}
}

// Scenario: two concurrent callbacks for the same tool_call → exactly one 202
// and one 409 (the partial unique index uq_runs_thread_tool_call enforces it).
func TestCallback_ConcurrentDedup(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cb8")
	insertOriginalRun(t, e, "run-orig-8", "th-cb8", e.agentID, "success")

	tok := signCallbackToken(t, e, callback.RefClaims{ThreadID: "th-cb8", RunID: "run-orig-8", ToolCallID: "tc-8"})
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		codes   []int
		routers = [2]*gin.Engine{e.extRouter(), e.extRouter()}
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/callbacks/mcp/th-cb8/run-orig-8?ref_token="+tok, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			routers[i].ServeHTTP(w, req)
			mu.Lock()
			codes = append(codes, w.Code)
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	accepted, conflict := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			conflict++
		}
	}
	if accepted != 1 || conflict != 1 {
		t.Errorf("codes = %v, want exactly one 202 + one 409", codes)
	}
}
