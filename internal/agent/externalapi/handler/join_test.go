package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// newReqWithLastEventID builds a GET request carrying a Last-Event-ID header.
func newReqWithLastEventID(method, path, lastEventID string) *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	req.Header.Set("Last-Event-ID", lastEventID)
	return req
}

// joinRouter mounts the join route behind a JWT-shim that sets user_id +
// is_platform_admin (default false). The handler does its own RBAC inline.
func joinRouter(h *Handler, userID string, isAdmin bool) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("is_platform_admin", isAdmin)
		c.Next()
	})
	h.RegisterJoin(g)
	return r
}

func newJoinHandler(store *testStore, sub streambridge.Subscriber, rbacStore rbac.Store) *Handler {
	return NewHandler(store, nil, HandlerConfig{
		Subscriber:   sub,
		CancelStore:  store,
		Publisher:    &fakePublisher{},
		RBACStore:    rbacStore,
		HeartbeatGap: 50 * time.Millisecond,
	})
}

// TestJoin_TermalRunReplaysEnd verifies joining an already-ended run (events
// buffered in the Stream) immediately delivers the end frame and closes.
func TestJoin_TerminalRunReplaysEnd(t *testing.T) {
	store := newTestStore()
	store.runs["run-end"] = run.RunResult{RunID: "run-end", AgentID: "agent-sb"}
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	// Publish a token + end before joining (buffered; memory backend replays).
	ctx := context.Background()
	_ = mb.Publish(ctx, "run-end", streambridge.EventTypeToken, []byte(`{"delta":"x"}`))
	_ = mb.PublishEnd(ctx, "run-end", []byte(`{"status":"success"}`))

	h := newJoinHandler(store, mb, &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: true})
	r := joinRouter(h, "u_1", false)

	w := doJSON(t, r, http.MethodGet, "/api/threads/t1/runs/run-end/join", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: token") || !strings.Contains(body, "event: end") {
		t.Errorf("body missing token/end:\n%s", body)
	}
	if strings.Contains(body, "event: pending") {
		t.Errorf("join must not emit a pending frame:\n%s", body)
	}
}

// TestJoin_InProgressRunStreamsEvents verifies a live run forwards events as
// they arrive, then closes on end.
func TestJoin_InProgressRunStreamsEvents(t *testing.T) {
	store := newTestStore()
	store.runs["run-live"] = run.RunResult{RunID: "run-live", AgentID: "agent-sb"}
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	h := newJoinHandler(store, mb, &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: true})
	r := joinRouter(h, "u_1", false)

	done := make(chan *string, 1)
	go func() {
		w := doJSON(t, r, http.MethodGet, "/api/threads/t1/runs/run-live/join", "")
		s := w.Body.String()
		done <- &s
	}()
	// Publish a token then end after the join has subscribed.
	time.Sleep(40 * time.Millisecond)
	_ = mb.Publish(context.Background(), "run-live", streambridge.EventTypeToken, []byte(`{"delta":"y"}`))
	_ = mb.PublishEnd(context.Background(), "run-live", []byte(`{"status":"success"}`))

	select {
	case body := <-done:
		if !strings.Contains(*body, "event: token") || !strings.Contains(*body, "event: end") {
			t.Errorf("body missing token/end:\n%s", *body)
		}
	case <-time.After(time.Second):
		t.Fatal("join did not return after end")
	}
}

func TestJoin_RunNotFound(t *testing.T) {
	store := newTestStore()
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	h := newJoinHandler(store, mb, &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: true})
	r := joinRouter(h, "u_1", false)

	w := doJSON(t, r, http.MethodGet, "/api/threads/t1/runs/missing/join", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w.Body.Bytes()); code != "run_not_found" {
		t.Errorf("error code = %q, want run_not_found", code)
	}
}

func TestJoin_DeniedNonMember(t *testing.T) {
	store := newTestStore()
	store.runs["run-d"] = run.RunResult{RunID: "run-d", AgentID: "agent-sb"}
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	// Not owner (owner=false) + role below read ("member") → 403 agent_role_denied.
	rb := &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: false, role: "member"}
	h := newJoinHandler(store, mb, rb)
	r := joinRouter(h, "u_1", false)

	w := doJSON(t, r, http.MethodGet, "/api/threads/t1/runs/run-d/join", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w.Body.Bytes()); code != "agent_role_denied" {
		t.Errorf("error code = %q, want agent_role_denied", code)
	}
}

func TestJoin_PlatformAdminBypass(t *testing.T) {
	store := newTestStore()
	store.runs["run-adm"] = run.RunResult{RunID: "run-adm", AgentID: "agent-sb"}
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })
	_ = mb.PublishEnd(context.Background(), "run-adm", []byte(`{"status":"success"}`))
	// Platform admin bypasses the role check even with a denying store.
	h := newJoinHandler(store, mb, &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: false, role: "member"})
	r := joinRouter(h, "u_1", true)

	w := doJSON(t, r, http.MethodGet, "/api/threads/t1/runs/run-adm/join", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestJoin_EventLogExpired410(t *testing.T) {
	store := newTestStore()
	store.runs["run-gone"] = run.RunResult{RunID: "run-gone", AgentID: "agent-sb"}
	mb := streambridge.NewMemoryBackend() // never published → lastEventID resume expires
	t.Cleanup(func() { _ = mb.Close() })
	h := newJoinHandler(store, mb, &fakeRBACStore{agentID: "agent-sb", teamID: "team-1", owner: true})
	r := joinRouter(h, "u_1", false)

	req := newReqWithLastEventID(http.MethodGet, "/api/threads/t1/runs/run-gone/join", "0-3")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w.Body.Bytes()); code != "event_log_expired" {
		t.Errorf("error code = %q, want event_log_expired", code)
	}
}
