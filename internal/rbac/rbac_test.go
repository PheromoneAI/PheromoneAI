package rbac

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

// runMW builds a gin engine with the given middleware applied to a route, then
// fires a request with the given path and (simulated JWT) context values.
func runMW(t *testing.T, mw gin.HandlerFunc, method, path string, userID string, isAdmin bool, routePath string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	// simulate the JWT middleware setting context before RBAC runs
	r.Use(func(c *gin.Context) {
		c.Set(ctxUserIDKey, userID)
		c.Set(ctxIsAdminKey, isAdmin)
		c.Next()
	})
	r.Handle(method, routePath, mw, func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	r.ServeHTTP(w, req)
	return w
}

// ---------------- RequirePlatformAdmin ----------------

func TestRequirePlatformAdmin_AdminPasses(t *testing.T) {
	r := New(newFakeStore())
	w := runMW(t, r.RequirePlatformAdmin(), http.MethodGet, "/api/admin/teams", "u_admin", true, "/api/admin/teams")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

func TestRequirePlatformAdmin_NonAdminDenied(t *testing.T) {
	r := New(newFakeStore())
	w := runMW(t, r.RequirePlatformAdmin(), http.MethodGet, "/api/admin/teams", "u_1", false, "/api/admin/teams")
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
	if !strings.Contains(w.Body.String(), "platform_admin_required") {
		t.Errorf("body %q should contain platform_admin_required", w.Body.String())
	}
}

// ---------------- RequireTeamRole ----------------

func TestRequireTeamRole_AdminShortCircuit(t *testing.T) {
	store := newFakeStore()
	r := New(store)
	// platform admin, no team membership at all
	w := runMW(t, r.RequireTeamRole(TeamRoleAdmin), http.MethodGet, "/api/teams/t1/members", "u_admin", true, "/api/teams/:team_id/members")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (admin bypass)", w.Code)
	}
	if store.teamRoleLookups != 0 {
		t.Errorf("admin bypass must not query team_members; got %d lookups", store.teamRoleLookups)
	}
}

func TestRequireTeamRole_RoleMatchPasses(t *testing.T) {
	store := newFakeStore()
	store.teamRoles["t1:u_1"] = TeamRoleAdmin
	r := New(store)
	w := runMW(t, r.RequireTeamRole(TeamRoleAdmin, TeamRoleOwner), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

func TestRequireTeamRole_RoleMismatchDenied(t *testing.T) {
	store := newFakeStore()
	store.teamRoles["t1:u_1"] = TeamRoleMember
	r := New(store)
	w := runMW(t, r.RequireTeamRole(TeamRoleAdmin), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
	// body must NOT leak the actual role
	if strings.Contains(w.Body.String(), "member") {
		t.Errorf("403 body %q must not leak the user's role", w.Body.String())
	}
}

func TestRequireTeamRole_NonMemberDenied(t *testing.T) {
	store := newFakeStore()
	r := New(store)
	w := runMW(t, r.RequireTeamRole(TeamRoleMember), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 (non-member)", w.Code)
	}
}

func TestRequireTeamRole_MissingTeamID(t *testing.T) {
	r := New(newFakeStore())
	// route without :team_id param
	w := runMW(t, r.RequireTeamRole(TeamRoleMember), http.MethodGet, "/api/teams", "u_1", false, "/api/teams")
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 missing_team_id", w.Code)
	}
	if !strings.Contains(w.Body.String(), "missing_team_id") {
		t.Errorf("body %q should contain missing_team_id", w.Body.String())
	}
}

func TestRequireTeamRole_TidParamAlsoWorks(t *testing.T) {
	store := newFakeStore()
	store.teamRoles["t1:u_1"] = TeamRoleMember
	r := New(store)
	// route uses :tid instead of :team_id
	w := runMW(t, r.RequireTeamRole(TeamRoleMember), http.MethodGet, "/api/teams/t1/agents", "u_1", false, "/api/teams/:tid/agents")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (tid param)", w.Code)
	}
}

// ---------------- RequireAgentRole ----------------

func seedAgent(store *fakeStore, agentID, teamID, name string) {
	store.agentTeams[agentID] = teamID
	store.byNameInTeam[teamID+":"+name] = agentID
	store.byName[name] = append(store.byName[name], AgentResolution{AgentID: agentID, TeamID: teamID})
}

func TestRequireAgentRole_TeamOwnerShortCircuit(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	store.owners["t1:u_owner"] = true
	// owner has NO agent_members row at all
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleAdmin), http.MethodGet, "/api/agents/rewriter", "u_owner", false, "/api/agents/:agent_name")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (owner bypass)", w.Code)
	}
	// owner bypassed, so agent_members must not be queried
	if store.agentRoleLookups != 0 {
		t.Errorf("owner bypass must not query agent_members; got %d", store.agentRoleLookups)
	}
}

func TestRequireAgentRole_AgentRoleMatchPasses(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	store.agentRoles["agent_a:u_writer"] = AgentRoleWrite
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleWrite, AgentRoleAdmin), http.MethodPut, "/api/agents/rewriter", "u_writer", false, "/api/agents/:agent_name")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

func TestRequireAgentRole_RoleMismatchDenied(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	store.agentRoles["agent_a:u_reader"] = AgentRoleRead
	r := New(store)
	// reader tries a write-only action
	w := runMW(t, r.RequireAgentRole(AgentRoleWrite, AgentRoleAdmin), http.MethodPut, "/api/agents/rewriter", "u_reader", false, "/api/agents/:agent_name")
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
	if !strings.Contains(w.Body.String(), "agent_role_denied") {
		t.Errorf("body %q should contain agent_role_denied", w.Body.String())
	}
}

func TestRequireAgentRole_NoRoleDenied(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/agents/rewriter", "u_nobody", false, "/api/agents/:agent_name")
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 (no agent role)", w.Code)
	}
}

func TestRequireAgentRole_AgentNotFound(t *testing.T) {
	store := newFakeStore()
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/agents/ghost", "u_1", false, "/api/agents/:agent_name")
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 agent_not_found", w.Code)
	}
	if !strings.Contains(w.Body.String(), "agent_not_found") {
		t.Errorf("body %q should contain agent_not_found", w.Body.String())
	}
}

func TestRequireAgentRole_NameAmbiguous(t *testing.T) {
	store := newFakeStore()
	// same name in two teams, no team context in URL
	seedAgent(store, "agent_a", "t1", "dup")
	seedAgent(store, "agent_b", "t2", "dup")
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/agents/dup", "u_1", false, "/api/agents/:agent_name")
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 agent_name_ambiguous", w.Code)
	}
	if !strings.Contains(w.Body.String(), "agent_name_ambiguous") {
		t.Errorf("body %q should contain agent_name_ambiguous", w.Body.String())
	}
}

func TestRequireAgentRole_NameResolvedInTeamContext(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "dup")
	seedAgent(store, "agent_b", "t2", "dup")
	store.agentRoles["agent_a:u_1"] = AgentRoleRead
	r := New(store)
	// URL with team context disambiguates
	w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/teams/t1/agents/dup", "u_1", false, "/api/teams/:tid/agents/:agent_name")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (resolved in team context); body: %s", w.Code, w.Body.String())
	}
}

func TestRequireAgentRole_AdminBypass(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	r := New(store)
	w := runMW(t, r.RequireAgentRole(AgentRoleAdmin), http.MethodGet, "/api/agents/rewriter", "u_admin", true, "/api/agents/:agent_name")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (admin bypass)", w.Code)
	}
	if store.resolveLookups != 0 {
		t.Errorf("admin bypass must not resolve agent; got %d", store.resolveLookups)
	}
}

func TestRequireAgentRole_ByAgentID(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	store.agentRoles["agent_a:u_1"] = AgentRoleRead
	r := New(store)
	// ref looks like an agent id → resolved by id, not name
	w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/agents/agent_a", "u_1", false, "/api/agents/:agent_name")
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (resolved by id); body: %s", w.Code, w.Body.String())
	}
}

// ---------------- caching ----------------

func TestCache_TeamRoleCached(t *testing.T) {
	store := newFakeStore()
	store.teamRoles["t1:u_1"] = TeamRoleMember
	r := New(store)

	for i := 0; i < 3; i++ {
		w := runMW(t, r.RequireTeamRole(TeamRoleMember), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
		if w.Code != http.StatusOK {
			t.Fatalf("iter %d: status = %d", i, w.Code)
		}
	}
	if store.teamRoleLookups != 1 {
		t.Errorf("teamRoleLookups = %d, want 1 (cached after first)", store.teamRoleLookups)
	}
}

func TestCache_InvalidateTeamForcesRefresh(t *testing.T) {
	store := newFakeStore()
	store.teamRoles["t1:u_1"] = TeamRoleMember
	r := New(store)

	w := runMW(t, r.RequireTeamRole(TeamRoleMember), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
	if w.Code != http.StatusOK {
		t.Fatalf("first: status = %d", w.Code)
	}

	// simulate a role change + explicit invalidation
	store.teamRoles["t1:u_1"] = TeamRoleAdmin
	r.InvalidateTeam("t1", "u_1")

	w = runMW(t, r.RequireTeamRole(TeamRoleAdmin), http.MethodGet, "/api/teams/t1/members", "u_1", false, "/api/teams/:team_id/members")
	if w.Code != http.StatusOK {
		t.Errorf("after invalidate: status = %d, want 200 (admin now allowed)", w.Code)
	}
	if store.teamRoleLookups != 2 {
		t.Errorf("teamRoleLookups = %d, want 2 (re-queried after invalidate)", store.teamRoleLookups)
	}
}

func TestCache_AgentRoleCachedAcrossEndpoints(t *testing.T) {
	store := newFakeStore()
	seedAgent(store, "agent_a", "t1", "rewriter")
	store.agentRoles["agent_a:u_1"] = AgentRoleRead
	r := New(store)

	// two requests for the same agent/user → resolve + owner + agentRole cached
	for i := 0; i < 2; i++ {
		w := runMW(t, r.RequireAgentRole(AgentRoleRead), http.MethodGet, "/api/agents/rewriter", "u_1", false, "/api/agents/:agent_name")
		if w.Code != http.StatusOK {
			t.Fatalf("iter %d: status = %d", i, w.Code)
		}
	}
	if store.resolveLookups != 1 {
		t.Errorf("resolveLookups = %d, want 1 (cached)", store.resolveLookups)
	}
	if store.agentRoleLookups != 1 {
		t.Errorf("agentRoleLookups = %d, want 1 (cached)", store.agentRoleLookups)
	}
}
