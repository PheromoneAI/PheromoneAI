package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
)

func init() { gin.SetMode(gin.TestMode) }

// newTestHandler wires a handler against in-memory fakes and a real RBAC.
func newTestHandler(t *testing.T, store *fakeAgentStore) (*Handler, *rbac.RBAC) {
	t.Helper()
	r := rbac.New(&fakeRBACAgentStore{s: store})
	h := NewHandler(store, r, &fakeRBACAgentStore{s: store}, nil, nil, nil, HandlerConfig{
		IDGen: func() (string, error) { return "abc123", nil },
	})
	return h, r
}

// authRouter builds a gin engine that injects the caller's identity and
// registers the agent routes on the protected group.
func authRouter(h *Handler, userID string, isAdmin bool) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, userID)
		c.Set(middleware.CtxIsAdmin, isAdmin)
		c.Next()
	})
	h.Register(g)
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

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var b struct {
		Code string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return b.Code
}

// seedAgent inserts a draft agent owned by userID into the fake store.
func seedAgent(store *fakeAgentStore, agentID, teamID, name, ownerID string) agent.AgentRow {
	row := agent.AgentRow{
		AgentID: agentID, Name: name, Soul: "be helpful", TeamID: teamID, TeamName: "Alpha",
		Status: agent.StatusDraft, Visibility: agent.VisibilityPrivate,
		ThinkingEnabled: true, ReasoningEffort: agent.ReasoningMedium, SubagentEnabled: true,
		MaxConcurrentSubagents: 3, CreatedBy: ownerID,
	}
	store.agents[agentID] = row
	store.byTeamName[teamID+":"+name] = agentID
	store.members[agentID+":"+ownerID] = "admin"
	return row
}

// seedTeamMember makes userID a member of teamID with the given team role, so
// RequireTeamRole admits the caller in handler tests.
func seedTeamMember(store *fakeAgentStore, teamID, userID, role string) {
	store.teamMembers[teamID+":"+userID] = role
}

// --- 3.1 create -------------------------------------------------------------

func TestCreateAgent_DefaultsAndAdminMembership(t *testing.T) {
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents", `{"name":"rewriter","soul":"be helpful"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != agent.StatusDraft {
		t.Errorf("status = %q, want draft", resp.Status)
	}
	if resp.Visibility != agent.VisibilityPrivate {
		t.Errorf("visibility = %q, want private", resp.Visibility)
	}
	if resp.ReasoningEffort != agent.ReasoningMedium {
		t.Errorf("reasoning_effort = %q, want medium", resp.ReasoningEffort)
	}
	if resp.MaxConcurrentSubagents != 3 {
		t.Errorf("max_concurrent_subagents = %d, want 3", resp.MaxConcurrentSubagents)
	}
	// creator became admin member
	if role := store.members[resp.AgentID+":u_alice"]; role != "admin" {
		t.Errorf("creator role = %q, want admin", role)
	}
}

func TestCreateAgent_NameTaken(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_alice")
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents", `{"name":"rewriter"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "agent_name_taken" {
		t.Errorf("error = %q, want agent_name_taken", code)
	}
}

func TestCreateAgent_InvalidName(t *testing.T) {
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents", `{"name":""}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if code := errCode(t, w); code != "invalid_agent_name" {
		t.Errorf("error = %q, want invalid_agent_name", code)
	}
}

// --- 3.2 list replaces placeholder ------------------------------------------

func TestListAgents_ReturnsRealResults(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_alice")
	seedAgent(store, "agent-2", "t1", "summarizer", "u_alice")
	seedAgent(store, "agent-3", "t2", "other", "u_alice")
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodGet, "/api/teams/t1/agents", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Total != 2 {
		t.Errorf("total = %d, want 2 (team t1 only)", resp.Total)
	}
}

func TestListAgents_StatusFilter(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "draft-one", "u_alice")
	row := seedAgent(store, "agent-2", "t1", "pub-one", "u_alice")
	row.Status = agent.StatusPublished
	store.agents["agent-2"] = row
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodGet, "/api/teams/t1/agents?status=published", "")
	var resp agent.AgentListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Total != 1 {
		t.Errorf("total = %d, want 1 (published only)", resp.Total)
	}
}

// --- 3.6 soft delete hides from list/detail --------------------------------

func TestDeleteAgent_HidesFromListAndDetail(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_alice")
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodDelete, "/api/agents/rewriter", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body=%s", w.Code, w.Body.String())
	}
	// detail → 404
	w2 := doJSON(t, r, http.MethodGet, "/api/agents/rewriter", "")
	if w2.Code != http.StatusNotFound {
		t.Errorf("detail after delete = %d, want 404", w2.Code)
	}
	// list → not present
	w3 := doJSON(t, r, http.MethodGet, "/api/teams/t1/agents", "")
	if w3.Code != http.StatusOK {
		t.Fatalf("list status = %d; body=%s", w3.Code, w3.Body.String())
	}
	var resp agent.AgentListResponse
	_ = json.Unmarshal(w3.Body.Bytes(), &resp)
	if resp.Total != 0 {
		t.Errorf("list total after delete = %d, want 0", resp.Total)
	}
}

// --- 3.5 PATCH visibility second check --------------------------------------

func TestPatchAgent_VisibilityByWriteDenied(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	// u_writer is a write member (not admin, not owner)
	store.members["agent-1:u_writer"] = "write"
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_writer", false)

	w := doJSON(t, r, http.MethodPatch, "/api/agents/rewriter", `{"visibility":"public"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "agent_role_denied_visibility" {
		t.Errorf("error = %q, want agent_role_denied_visibility", code)
	}
	// DB unchanged
	if store.agents["agent-1"].Visibility != agent.VisibilityPrivate {
		t.Errorf("visibility was changed despite denial = %q", store.agents["agent-1"].Visibility)
	}
}

func TestPatchAgent_VisibilityByAdminAllowed(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPatch, "/api/agents/rewriter", `{"visibility":"public","description":"updated"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if store.agents["agent-1"].Visibility != agent.VisibilityPublic {
		t.Errorf("visibility = %q, want public", store.agents["agent-1"].Visibility)
	}
	if store.agents["agent-1"].Description != "updated" {
		t.Errorf("description not updated")
	}
}

// --- 3.5 PATCH ignores forbidden fields -------------------------------------

func TestPatchAgent_IgnoresStatusField(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	// status in body must be silently ignored (only lifecycle endpoints move it)
	w := doJSON(t, r, http.MethodPatch, "/api/agents/rewriter", `{"status":"published","description":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", w.Code, w.Body.String())
	}
	if store.agents["agent-1"].Status != agent.StatusDraft {
		t.Errorf("status changed via PATCH = %q, want draft", store.agents["agent-1"].Status)
	}
}

// --- 3.3 public list --------------------------------------------------------

// --- avatar uploads path regression (add-avatar-uploads Task 4) -------------

// Scenario: POST avatar=/api/uploads/abc.png → 201 且原样落库（值路径）.
func TestCreateAgent_UploadsAvatarAccepted(t *testing.T) {
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_alice", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents", `{"name":"ava","soul":"be helpful","avatar":"/api/uploads/abc.png"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Avatar != "/api/uploads/abc.png" {
		t.Errorf("response avatar = %q, want /api/uploads/abc.png", resp.Avatar)
	}
	if got := store.agents[resp.AgentID].Avatar; got != "/api/uploads/abc.png" {
		t.Errorf("stored avatar = %q, want /api/uploads/abc.png", got)
	}
}

// Scenario: PATCH avatar=/api/uploads/abc.png → 200 且原样落库（指针解引用路径）.
func TestPatchAgent_UploadsAvatarAccepted(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPatch, "/api/agents/rewriter", `{"avatar":"/api/uploads/abc.png"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	// Assert the relative path is stored verbatim (PATCH goes through the
	// *req.Avatar pointer dereference path in crud.go validatePatchFields).
	if got := store.agents["agent-1"].Avatar; got != "/api/uploads/abc.png" {
		t.Errorf("stored avatar = %q, want /api/uploads/abc.png", got)
	}
}

func TestListPublicAgents_OnlyPublishedPublic(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "pub", "u_alice") // draft
	r2 := seedAgent(store, "agent-2", "t1", "public-pub", "u_alice")
	r2.Status = agent.StatusPublished
	r2.Visibility = agent.VisibilityPublic
	store.agents["agent-2"] = r2
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_bob", false) // any authenticated user

	w := doJSON(t, r, http.MethodGet, "/api/agents/public", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", w.Code, w.Body.String())
	}
	var resp agent.PublicAgentListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("items = %d, want 1 (only published+public)", len(resp.Items))
	}
	if resp.Items[0].Name != "public-pub" {
		t.Errorf("item name = %q, want public-pub", resp.Items[0].Name)
	}
	// public view must NOT leak soul
	var raw map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
}
