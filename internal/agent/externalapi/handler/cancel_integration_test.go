//go:build integration

package handler_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// runStatus reads the bare status of a run by run_id (unscoped).
func runStatus(t *testing.T, e *extEnv, runID string) string {
	t.Helper()
	var status string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT status FROM runs WHERE run_id=$1`, runID).Scan(&status); err != nil {
		t.Fatalf("read status for %s: %v", runID, err)
	}
	return status
}

// Scenario: external cancel of a running run → 202, run flips to 'interrupted',
// and the cancel signal is XADDed to run:{rid}:cancel (one Stream entry).
func TestCancelExternal_RunningRunInterruptsAndXADDs(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cancel1")
	agentID := e.agentID
	bearer := e.bearerToken

	// Insert a running run owned by this agent (simulating the worker having
	// claimed it). worker_id is set so the heartbeat fallback would find it.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status, worker_id)
		 VALUES ('run-cancel-1', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'running', 'w-test')`, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/run-cancel-1/cancel",
		strings.NewReader(`{"action":"interrupt"}`))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if got := runStatus(t, e, "run-cancel-1"); got != "interrupted" {
		t.Errorf("run status = %q, want interrupted", got)
	}
	// The cancel Stream carries exactly one entry (action=interrupt).
	n, err := e.rdb.XLen(context.Background(), "run:run-cancel-1:cancel").Result()
	if err != nil {
		t.Fatalf("xlen: %v", err)
	}
	if n != 1 {
		t.Errorf("cancel stream len = %d, want 1", n)
	}
}

// Scenario: idempotent re-cancel of an already-interrupted run → 202
// idempotent=true, no second XADD.
func TestCancelExternal_IdempotentReCancel(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cancel2")
	agentID := e.agentID
	bearer := e.bearerToken

	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status, worker_id)
		 VALUES ('run-cancel-2', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'running', 'w-test')`, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.extRouter()
	doCancel := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/run-cancel-2/cancel",
			strings.NewReader(`{"action":"interrupt"}`))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w := doCancel()
	if w.Code != http.StatusAccepted {
		t.Fatalf("first cancel status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	w2 := doCancel()
	if w2.Code != http.StatusAccepted {
		t.Fatalf("second cancel status = %d, want 202; body=%s", w2.Code, w2.Body.String())
	}
	if !strings.Contains(w2.Body.String(), `"idempotent":true`) {
		t.Errorf("second cancel body missing idempotent:true: %s", w2.Body.String())
	}
	// Still exactly one cancel entry (the re-cancel does NOT re-XADD).
	n, _ := e.rdb.XLen(context.Background(), "run:run-cancel-2:cancel").Result()
	if n != 1 {
		t.Errorf("cancel stream len after re-cancel = %d, want 1 (no re-XADD)", n)
	}
}

// Scenario: cancel of a terminal (success) run → 409 run_already_terminated.
func TestCancelExternal_TerminalRunConflict(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cancel3")
	agentID := e.agentID
	bearer := e.bearerToken

	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status)
		 VALUES ('run-cancel-3', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'success')`, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+agentID+"/runs/run-cancel-3/cancel", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "run_already_terminated") {
		t.Errorf("body missing run_already_terminated: %s", w.Body.String())
	}
}

// Scenario: external cancel of another agent's run → 404 run_not_found (token A
// cannot cancel token B's run; no enumeration leak).
func TestCancelExternal_CrossAgentNotFound(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cancel4")
	ownerAgentID := e.agentID

	e.createAndPublish(t, "cancel5")
	callerAgentID := e.agentID
	callerBearer := e.bearerToken

	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status, worker_id)
		 VALUES ('run-cross-cancel', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'running', 'w-test')`, ownerAgentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.extRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+callerAgentID+"/runs/run-cross-cancel/cancel", nil)
	req.Header.Set("Authorization", "Bearer "+callerBearer)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
	// The run is untouched (still running, not interrupted).
	if got := runStatus(t, e, "run-cross-cancel"); got != "running" {
		t.Errorf("cross-agent cancel mutated run status to %q, want running", got)
	}
}

// Scenario: internal cancel (admin JWT domain) by a read-role member → 202 +
// interrupted + cancel Stream entry.
func TestCancelInternal_ReadRoleInterrupts(t *testing.T) {
	dbtest.SkipWithoutDocker(t)
	e := newExtEnv(t)
	e.createAndPublish(t, "cancel6")
	agentID := e.agentID

	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO runs (run_id, thread_id, assistant_id, source, input, metadata_json, status, worker_id)
		 VALUES ('run-cancel-6', 't', $1, 'api', '[]'::jsonb, '{}'::jsonb, 'running', 'w-test')`, agentID); err != nil {
		t.Fatalf("insert run: %v", err)
	}

	r := e.sandboxEngine()
	// sandboxEngine mounts sandbox/join/cancel behind the admin JWT-shim as the
	// owner (read-or-above); POST the internal cancel route.
	req := httptest.NewRequest(http.MethodPost, "/api/threads/t/runs/run-cancel-6/cancel", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if got := runStatus(t, e, "run-cancel-6"); got != "interrupted" {
		t.Errorf("run status = %q, want interrupted", got)
	}
	n, _ := e.rdb.XLen(context.Background(), "run:run-cancel-6:cancel").Result()
	if n != 1 {
		t.Errorf("cancel stream len = %d, want 1", n)
	}
}
