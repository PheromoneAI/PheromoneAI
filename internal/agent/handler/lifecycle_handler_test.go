package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
)

// --- 4. lifecycle transition matrix (handler-level, complements lifecycle_test) --

func publishableAgent(store *fakeAgentStore, agentID, teamID, name, ownerID string) agent.AgentRow {
	row := seedAgent(store, agentID, teamID, name, ownerID)
	row.Soul = "be helpful"
	store.agents[agentID] = row
	return row
}

func TestPublishAgent_DraftToPublished(t *testing.T) {
	store := newFakeAgentStore()
	publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/publish", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Status != agent.StatusPublished {
		t.Errorf("status = %q, want published", resp.Status)
	}
}

func TestPublishAgent_ArchivedRejected(t *testing.T) {
	store := newFakeAgentStore()
	row := publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	row.Status = agent.StatusArchived
	store.agents["agent-1"] = row
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/publish", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "invalid_status_transition" {
		t.Errorf("error = %q, want invalid_status_transition", code)
	}
	var body struct {
		Details map[string]any `json:"details"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Details["current_status"] != agent.StatusArchived {
		t.Errorf("details.current_status = %v, want archived", body.Details["current_status"])
	}
	if body.Details["requested_action"] != "publish" {
		t.Errorf("details.requested_action = %v, want publish", body.Details["requested_action"])
	}
}

func TestPublishAgent_SoulRequired(t *testing.T) {
	store := newFakeAgentStore()
	row := seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	row.Soul = "" // no soul
	store.agents["agent-1"] = row
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/publish", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "soul_required" {
		t.Errorf("error = %q, want soul_required", code)
	}
	// status unchanged
	if store.agents["agent-1"].Status != agent.StatusDraft {
		t.Errorf("status changed despite soul_required = %q", store.agents["agent-1"].Status)
	}
}

func TestPublishAgent_DisabledModelRejected(t *testing.T) {
	store := newFakeAgentStore()
	row := publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	row.ModelName = "tm-disabled"
	store.agents["agent-1"] = row
	store.modelExists["t1:tm-disabled"] = false // disabled
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/publish", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "model_not_available" {
		t.Errorf("error = %q, want model_not_available", code)
	}
}

func TestDisableAgent_OnlyFromPublished(t *testing.T) {
	store := newFakeAgentStore()
	// draft cannot be disabled
	row := publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	row.Status = agent.StatusDraft
	store.agents["agent-1"] = row
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/disable", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("draft→disable status = %d, want 409; body=%s", w.Code, w.Body.String())
	}

	// published can be disabled
	row.Status = agent.StatusPublished
	store.agents["agent-1"] = row
	w2 := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/disable", "")
	if w2.Code != http.StatusOK {
		t.Fatalf("published→disable status = %d, want 200; body=%s", w2.Code, w2.Body.String())
	}
	if store.agents["agent-1"].Status != agent.StatusDisabled {
		t.Errorf("status = %q, want disabled", store.agents["agent-1"].Status)
	}
}

func TestArchiveAndRestore(t *testing.T) {
	store := newFakeAgentStore()
	row := publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	row.Status = agent.StatusPublished
	store.agents["agent-1"] = row
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	// published → archived
	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/archive", "")
	if w.Code != http.StatusOK {
		t.Fatalf("archive status = %d; body=%s", w.Code, w.Body.String())
	}
	if store.agents["agent-1"].Status != agent.StatusArchived {
		t.Fatalf("status = %q, want archived", store.agents["agent-1"].Status)
	}
	// archived → draft (restore)
	w2 := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/restore", "")
	if w2.Code != http.StatusOK {
		t.Fatalf("restore status = %d; body=%s", w2.Code, w2.Body.String())
	}
	if store.agents["agent-1"].Status != agent.StatusDraft {
		t.Errorf("status = %q, want draft after restore", store.agents["agent-1"].Status)
	}
}

func TestRestoreAgent_OnlyFromArchived(t *testing.T) {
	store := newFakeAgentStore()
	publishableAgent(store, "agent-1", "t1", "rewriter", "u_admin") // draft
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/restore", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("draft→restore status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "invalid_status_transition" {
		t.Errorf("error = %q, want invalid_status_transition", code)
	}
}
