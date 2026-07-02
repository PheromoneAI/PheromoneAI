package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
)

// --- 5. duplicate -----------------------------------------------------------

func TestDuplicateAgent_CopiesLinksAndIsDraftPrivate(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	store.skills["agent-1"] = []string{"skl-a", "skl-b"}
	store.mcps["agent-1"] = []string{"mcp-1"}
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/duplicate", `{"new_name":"rewriter-v2"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Status != agent.StatusDraft {
		t.Errorf("status = %q, want draft", resp.Status)
	}
	if resp.Visibility != agent.VisibilityPrivate {
		t.Errorf("visibility = %q, want private (copy must not inherit public)", resp.Visibility)
	}
	// links copied
	newID := resp.AgentID
	if len(store.skills[newID]) != 2 {
		t.Errorf("copied skills = %v, want 2", store.skills[newID])
	}
	if len(store.mcps[newID]) != 1 {
		t.Errorf("copied mcps = %v, want 1", store.mcps[newID])
	}
	// operator is the sole admin member
	if role := store.members[newID+":u_admin"]; role != "admin" {
		t.Errorf("operator role = %q, want admin", role)
	}
}

func TestDuplicateAgent_NameTaken(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	seedAgent(store, "agent-2", "t1", "existing", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/duplicate", `{"new_name":"existing"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "agent_name_taken" {
		t.Errorf("error = %q, want agent_name_taken", code)
	}
}

func TestDuplicateAgent_CrossTeamNotSupported(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/agents/rewriter/duplicate", `{"new_name":"copy","target_team_id":"t2"}`)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "cross_team_duplicate_not_supported" {
		t.Errorf("error = %q, want cross_team_duplicate_not_supported", code)
	}
}

// --- 6. import / export -----------------------------------------------------

func TestExportAgent_ReturnsPortableJSON(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	store.skills["agent-1"] = []string{"content-style"}
	store.mcps["agent-1"] = []string{"pre_audit"}
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodGet, "/api/agents/rewriter/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", w.Code, w.Body.String())
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "rewriter") {
		t.Errorf("Content-Disposition = %q, want attachment with name", cd)
	}
	var exp agent.AgentExport
	if err := json.Unmarshal(w.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.SchemaVersion != agent.ExportSchemaVersion {
		t.Errorf("schema_version = %q, want v0.1", exp.SchemaVersion)
	}
	if exp.Name != "rewriter" {
		t.Errorf("name = %q, want rewriter", exp.Name)
	}
	if len(exp.Skills) != 1 {
		t.Errorf("skills = %v, want 1", exp.Skills)
	}
	if len(exp.MCPServers) != 1 {
		t.Errorf("mcp_servers = %v, want 1", exp.MCPServers)
	}
}

func TestImportAgent_Success(t *testing.T) {
	store := newFakeAgentStore()
	store.skillByName["content-style"] = "skl-1"
	store.mcpByName["pre_audit"] = "mcp-1"
	store.modelByKey["t1:anthropic:claude-sonnet-4-6"] = "tm-1"
	seedTeamMember(store, "t1", "u_admin", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	body := `{"schema_version":"v0.1","name":"imported","soul":"be helpful","skills":[{"name":"content-style","version":"1.0.0"}],"mcp_servers":[{"name":"pre_audit"}],"model":{"provider":"anthropic","model_name":"claude-sonnet-4-6"},"thinking_enabled":true,"reasoning_effort":"medium","subagent_enabled":true,"max_concurrent_subagents":3}`
	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents/import", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp agent.AgentResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Status != agent.StatusDraft {
		t.Errorf("status = %q, want draft", resp.Status)
	}
	if resp.Visibility != agent.VisibilityPrivate {
		t.Errorf("visibility = %q, want private", resp.Visibility)
	}
	// links resolved
	if len(store.skills[resp.AgentID]) != 1 || store.skills[resp.AgentID][0] != "skl-1" {
		t.Errorf("imported skills = %v, want [skl-1]", store.skills[resp.AgentID])
	}
}

func TestImportAgent_InvalidSchema(t *testing.T) {
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_admin", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents/import", `{"schema_version":"v0.2","name":"x"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "invalid_export_schema" {
		t.Errorf("error = %q, want invalid_export_schema", code)
	}
}

func TestImportAgent_UnmatchedSkills(t *testing.T) {
	store := newFakeAgentStore()
	store.skillByName["content-style"] = "skl-1" // exists
	seedTeamMember(store, "t1", "u_admin", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	body := `{"schema_version":"v0.1","name":"imported","soul":"s","skills":[{"name":"content-style","version":"1.0.0"},{"name":"missing-skill","version":"1.0.0"}]}`
	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents/import", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "skill_not_found" {
		t.Errorf("error = %q, want skill_not_found", code)
	}
	var body2 struct {
		Details map[string]any `json:"details"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body2)
	unmatched, _ := body2.Details["unmatched"].(map[string]any)
	skills, _ := unmatched["skills"].([]any)
	if len(skills) != 1 || skills[0] != "missing-skill" {
		t.Errorf("unmatched.skills = %v, want [missing-skill]", skills)
	}
}

func TestImportAgent_ModelNotMatched(t *testing.T) {
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_admin", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	body := `{"schema_version":"v0.1","name":"imported","soul":"s","model":{"provider":"anthropic","model_name":"no-such-model"}}`
	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents/import", body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", w.Code, w.Body.String())
	}
	if code := errCode(t, w); code != "model_not_matched" {
		t.Errorf("error = %q, want model_not_matched", code)
	}
}

// export → import round trip with a name clash (spec scenario: export→import 同名报错)
func TestExportThenImport_SameNameRejected(t *testing.T) {
	store := newFakeAgentStore()
	seedAgent(store, "agent-1", "t1", "rewriter", "u_admin")
	seedTeamMember(store, "t1", "u_admin", "member")
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_admin", false)

	// export
	w := doJSON(t, r, http.MethodGet, "/api/agents/rewriter/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export status = %d", w.Code)
	}
	// re-import the same name into the same team → 409 agent_name_taken
	w2 := doJSON(t, r, http.MethodPost, "/api/teams/t1/agents/import", w.Body.String())
	if w2.Code != http.StatusConflict {
		t.Fatalf("re-import status = %d, want 409; body=%s", w2.Code, w2.Body.String())
	}
	if code := errCode(t, w2); code != "agent_name_taken" {
		t.Errorf("error = %q, want agent_name_taken", code)
	}
}
