package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// newCancelHandler builds a Handler whose fakePublisher is returned so the test
// can assert PublishCancel was (or was not) called.
func newCancelHandler(s *testStore, pub *fakePublisher, rbacStore rbac.Store) *Handler {
	return NewHandler(s, nil, HandlerConfig{
		Subscriber:  streambridge.NewMemoryBackend(),
		CancelStore: s,
		Publisher:   pub,
		RBACStore:   rbacStore,
	})
}

// cancelInternalRouter mounts the internal cancel route behind a JWT-shim that
// sets user_id + is_platform_admin (same shape as joinRouter).
func cancelInternalRouter(h *Handler, userID string, isAdmin bool) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("is_platform_admin", isAdmin)
		c.Next()
	})
	h.RegisterCancel(g)
	return r
}

// cancelExternalRouter mounts the external cancel route behind a shim that sets
// the credential context (simulating the Authenticator having admitted agentID).
func cancelExternalRouter(h *Handler, agentID string) *gin.Engine {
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

// cancelBody is the 202 response shape; idempotent distinguishes a first cancel
// from a re-cancel of an already-interrupted run.
type cancelBody struct {
	Error      string `json:"error,omitempty"`
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	Idempotent bool   `json:"idempotent"`
}

// Scenario: running run → 202 + cancel signal XADDed (PublishCancel called once).
func TestCancelExternal_RunningRunAccepted(t *testing.T) {
	store := newTestStore()
	store.runs["run-1"] = run.RunResult{RunID: "run-1", AgentID: "agent-A"}
	store.statuss["run-1"] = run.StatusRunning
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-1/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	var b cancelBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Status != run.StatusInterrupted {
		t.Errorf("status = %q, want interrupted", b.Status)
	}
	if b.Idempotent {
		t.Errorf("idempotent = true on first cancel, want false")
	}
	if pub.cancelCount() != 1 {
		t.Errorf("PublishCancel called %d times, want 1", pub.cancelCount())
	}
	if store.abortAction != run.ActionInterrupt {
		t.Errorf("abort_action = %q, want interrupt", store.abortAction)
	}
}

// Scenario: default action is interrupt when body omits action.
func TestCancelExternal_DefaultActionInterrupt(t *testing.T) {
	store := newTestStore()
	store.runs["run-2"] = run.RunResult{RunID: "run-2", AgentID: "agent-A"}
	store.statuss["run-2"] = run.StatusRunning
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-2/cancel", "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if store.abortAction != run.ActionInterrupt {
		t.Errorf("abort_action = %q, want interrupt (default)", store.abortAction)
	}
}

// Scenario: rollback action is recorded (the Worker epilogue reads it to pick
// failed vs cancelled).
func TestCancelExternal_RollbackAction(t *testing.T) {
	store := newTestStore()
	store.runs["run-3"] = run.RunResult{RunID: "run-3", AgentID: "agent-A"}
	store.statuss["run-3"] = run.StatusRunning
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-3/cancel", `{"action":"rollback"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if store.abortAction != run.ActionRollback {
		t.Errorf("abort_action = %q, want rollback", store.abortAction)
	}
}

// Scenario: illegal action → 400 invalid_cancel_action, no state change.
func TestCancelExternal_InvalidAction(t *testing.T) {
	store := newTestStore()
	store.runs["run-4"] = run.RunResult{RunID: "run-4", AgentID: "agent-A"}
	store.statuss["run-4"] = run.StatusRunning
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-4/cancel", `{"action":"nuke"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "invalid_cancel_action") {
		t.Errorf("body missing invalid_cancel_action: %s", w.Body.String())
	}
	if pub.cancelCount() != 0 {
		t.Errorf("PublishCancel called on invalid action, want 0")
	}
}

// Scenario: terminal run → 409 run_already_terminated, no PublishCancel.
func TestCancelExternal_TerminalRunConflict(t *testing.T) {
	store := newTestStore()
	store.runs["run-5"] = run.RunResult{RunID: "run-5", AgentID: "agent-A"}
	store.statuss["run-5"] = run.StatusSuccess
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-5/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "run_already_terminated") {
		t.Errorf("body missing run_already_terminated: %s", w.Body.String())
	}
	if pub.cancelCount() != 0 {
		t.Errorf("PublishCancel called on terminal run, want 0")
	}
}

// Scenario: already-interrupted run → 202 idempotent=true, no re-XADD.
func TestCancelExternal_AlreadyInterruptedIdempotent(t *testing.T) {
	store := newTestStore()
	store.runs["run-6"] = run.RunResult{RunID: "run-6", AgentID: "agent-A"}
	store.statuss["run-6"] = run.StatusInterrupted
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-6/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	var b cancelBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !b.Idempotent {
		t.Errorf("idempotent = false on re-cancel of interrupted run, want true")
	}
	if pub.cancelCount() != 0 {
		t.Errorf("PublishCancel called on idempotent re-cancel, want 0 (no re-XADD)")
	}
}

// Scenario: external cancel with a run belonging to ANOTHER agent → 404
// run_not_found (token A cannot cancel token B's run; no enumeration leak).
func TestCancelExternal_CrossAgentNotFound(t *testing.T) {
	store := newTestStore()
	store.runs["run-7"] = run.RunResult{RunID: "run-7", AgentID: "agent-B"}
	store.statuss["run-7"] = run.StatusRunning
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	// Authenticator resolved agent-A; the run belongs to agent-B.
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-7/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "run_not_found") {
		t.Errorf("body missing run_not_found: %s", w.Body.String())
	}
	if pub.cancelCount() != 0 {
		t.Errorf("PublishCancel called on cross-agent cancel, want 0")
	}
}

// Scenario: external cancel of an unknown run → 404 run_not_found.
func TestCancelExternal_UnknownRunNotFound(t *testing.T) {
	store := newTestStore()
	pub := &fakePublisher{}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-missing/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
}

// Scenario: internal cancel (admin JWT domain) by a read-role member → 202.
// The agent is resolved from the run (not the URL); RBAC is inline.
func TestCancelInternal_ReadRoleAccepted(t *testing.T) {
	store := newTestStore()
	store.runs["run-8"] = run.RunResult{RunID: "run-8", AgentID: "agent-sb"}
	store.statuss["run-8"] = run.StatusRunning
	pub := &fakePublisher{}
	rbacStore := &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: false, role: rbac.AgentRoleRead}
	h := newCancelHandler(store, pub, rbacStore)
	r := cancelInternalRouter(h, "u_1", false)

	w := doJSON(t, r, http.MethodPost, "/api/threads/t1/runs/run-8/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if pub.cancelCount() != 1 {
		t.Errorf("PublishCancel called %d times, want 1", pub.cancelCount())
	}
}

// Scenario: internal cancel by a non-member → 403 agent_role_denied (fail
// closed; the run's agent is resolved but the caller has no role).
func TestCancelInternal_NonMemberDenied(t *testing.T) {
	store := newTestStore()
	store.runs["run-9"] = run.RunResult{RunID: "run-9", AgentID: "agent-sb"}
	store.statuss["run-9"] = run.StatusRunning
	pub := &fakePublisher{}
	rbacStore := &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: false, role: "none"}
	h := newCancelHandler(store, pub, rbacStore)
	r := cancelInternalRouter(h, "u_outsider", false)

	w := doJSON(t, r, http.MethodPost, "/api/threads/t1/runs/run-9/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "agent_role_denied") {
		t.Errorf("body missing agent_role_denied: %s", w.Body.String())
	}
	if pub.cancelCount() != 0 {
		t.Errorf("PublishCancel called on denied cancel, want 0")
	}
}

// Scenario: internal cancel of an unknown run → 404 (GetRunAgentID miss before
// the RBAC check).
func TestCancelInternal_UnknownRunNotFound(t *testing.T) {
	store := newTestStore()
	pub := &fakePublisher{}
	rbacStore := &fakeRBACStore{agentID: "agent-sb", teamID: "team-1"}
	h := newCancelHandler(store, pub, rbacStore)
	r := cancelInternalRouter(h, "u_1", false)

	w := doJSON(t, r, http.MethodPost, "/api/threads/t1/runs/run-missing/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
}

// Scenario: a PublishCancel failure (Redis down) does NOT break the 202 — the
// cancel signal is best-effort; the heartbeat fallback channel still cancels the
// run within 5s.
func TestCancelExternal_PublishFailureStillAccepted(t *testing.T) {
	store := newTestStore()
	store.runs["run-10"] = run.RunResult{RunID: "run-10", AgentID: "agent-A"}
	store.statuss["run-10"] = run.StatusRunning
	pub := &fakePublisher{pubErr: context.DeadlineExceeded}
	h := newCancelHandler(store, pub, nil)
	r := cancelExternalRouter(h, "agent-A")

	w := doJSON(t, r, http.MethodPost, "/api/v1/agents/agent-A/runs/run-10/cancel", `{"action":"interrupt"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (publish is best-effort); body=%s", w.Code, w.Body.String())
	}
}
