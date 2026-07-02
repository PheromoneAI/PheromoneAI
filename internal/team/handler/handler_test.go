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
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/team"
)

func init() { gin.SetMode(gin.TestMode) }

// fakeTeamStore is an in-memory team.Store for handler unit tests.
type fakeTeamStore struct {
	mu          sync.Mutex
	teams       map[string]team.TeamRow
	members     map[string]team.MemberProfile // key teamID:userID
	users       map[string]bool
	agentCounts map[string]int64
}

func newFakeTeamStore() *fakeTeamStore {
	return &fakeTeamStore{
		teams:       map[string]team.TeamRow{},
		members:     map[string]team.MemberProfile{},
		users:       map[string]bool{},
		agentCounts: map[string]int64{},
	}
}

func (s *fakeTeamStore) CreateTeamWithOwner(ctx context.Context, p team.CreateTeamParams) (team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Mirror the ix_teams_name partial unique index: a live team with the same
	// name surfaces as a 23505 unique_violation, which createTeam maps to 409.
	for _, t := range s.teams {
		if t.Name == p.Name {
			return team.TeamRow{}, &pgconn.PgError{Code: "23505"}
		}
	}
	row := team.TeamRow{
		TeamID: p.TeamID, Name: p.Name, Description: p.Description, Avatar: p.Avatar,
		CreatedBy: p.CreatedBy, Role: team.RoleOwner, MemberCount: 1, AgentCount: 0,
	}
	s.teams[p.TeamID] = row
	s.members[p.TeamID+":"+p.CreatedBy] = team.MemberProfile{UserID: p.CreatedBy, Role: team.RoleOwner}
	return row, nil
}
func (s *fakeTeamStore) GetTeam(ctx context.Context, teamID string) (team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return team.TeamRow{}, team.ErrTeamNotFound
	}
	return t, nil
}
func (s *fakeTeamStore) GetTeamByName(ctx context.Context, name string) (team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.teams {
		if t.Name == name {
			return t, nil
		}
	}
	return team.TeamRow{}, team.ErrTeamNotFound
}
func (s *fakeTeamStore) ListTeamsByUser(ctx context.Context, userID string) ([]team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []team.TeamRow
	for k, m := range s.members {
		if !strings.HasSuffix(k, ":"+userID) {
			continue
		}
		teamID := strings.TrimSuffix(k, ":"+userID)
		t, ok := s.teams[teamID]
		if !ok {
			continue // soft-deleted team is invisible
		}
		t.Role = m.Role
		out = append(out, t)
	}
	return out, nil
}
func (s *fakeTeamStore) UpdateTeam(ctx context.Context, teamID, name, description, avatar string) (team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return team.TeamRow{}, team.ErrTeamNotFound
	}
	// Mirror ix_teams_name (partial unique index WHERE deleted_at IS NULL): a
	// live team other than this one with the same name surfaces as 23505, which
	// updateTeam maps to 409 team_name_taken. A row is allowed to equal itself,
	// so renaming to the team's own current name does not trip the index.
	for otherID, other := range s.teams {
		if otherID == teamID {
			continue
		}
		if other.Name == name {
			return team.TeamRow{}, &pgconn.PgError{Code: "23505"}
		}
	}
	t.Name, t.Description, t.Avatar = name, description, avatar
	s.teams[teamID] = t
	return t, nil
}
func (s *fakeTeamStore) SoftDelete(ctx context.Context, teamID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.teams, teamID)
	return nil
}
func (s *fakeTeamStore) CountAgentsByTeam(ctx context.Context, teamID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agentCounts[teamID], nil
}
func (s *fakeTeamStore) ListAllTeams(ctx context.Context, limit, offset int) ([]team.TeamRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []team.TeamRow
	for _, t := range s.teams {
		out = append(out, t)
	}
	return out, nil
}
func (s *fakeTeamStore) ListAllTeamsWithDeleted(ctx context.Context, limit, offset int) ([]team.TeamRow, error) {
	return s.ListAllTeams(ctx, limit, offset)
}
func (s *fakeTeamStore) CountAllTeams(ctx context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.teams)), nil
}
func (s *fakeTeamStore) CountAllTeamsWithDeleted(ctx context.Context) (int64, error) {
	return s.CountAllTeams(ctx)
}
func (s *fakeTeamStore) ListTeamMembers(ctx context.Context, teamID string) ([]team.MemberProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []team.MemberProfile
	for k, m := range s.members {
		if strings.HasPrefix(k, teamID+":") {
			out = append(out, m)
		}
	}
	return out, nil
}
func (s *fakeTeamStore) GetTeamMember(ctx context.Context, teamID, userID string) (team.MemberProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.members[teamID+":"+userID]
	if !ok {
		return team.MemberProfile{}, team.ErrTeamNotFound
	}
	return m, nil
}
func (s *fakeTeamStore) AddTeamMember(ctx context.Context, teamID, userID, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members[teamID+":"+userID] = team.MemberProfile{UserID: userID, Role: role}
	if t, ok := s.teams[teamID]; ok {
		t.MemberCount++
		s.teams[teamID] = t
	}
	return nil
}
func (s *fakeTeamStore) UpdateTeamMemberRole(ctx context.Context, teamID, userID, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.members[teamID+":"+userID]
	m.Role = role
	s.members[teamID+":"+userID] = m
	return nil
}
func (s *fakeTeamStore) RemoveTeamMember(ctx context.Context, teamID, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.members, teamID+":"+userID)
	if t, ok := s.teams[teamID]; ok {
		t.MemberCount--
		s.teams[teamID] = t
	}
	return nil
}
func (s *fakeTeamStore) CountTeamOwners(ctx context.Context, teamID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k, m := range s.members {
		if strings.HasPrefix(k, teamID+":") && m.Role == team.RoleOwner {
			n++
		}
	}
	return n, nil
}
func (s *fakeTeamStore) UpsertTeamOwner(ctx context.Context, teamID, userID string) error {
	return s.AddTeamMember(ctx, teamID, userID, team.RoleOwner)
}
func (s *fakeTeamStore) CountTeamsByUser(ctx context.Context, userID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k := range s.members {
		if strings.HasSuffix(k, ":"+userID) {
			n++
		}
	}
	return n, nil
}
func (s *fakeTeamStore) UserExists(ctx context.Context, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.users[userID], nil
}

// fakeRBACStore satisfies rbac.Store for unit tests; team role lookups read the
// same membership the handler mutated, so a membership change is immediately
// visible (simulating the post-invalidate refresh).
type fakeRBACStore struct {
	store *fakeTeamStore
}

func (f *fakeRBACStore) GetTeamMemberRole(ctx context.Context, teamID, userID string) (string, error) {
	m, err := f.store.GetTeamMember(ctx, teamID, userID)
	if err != nil {
		return "", rbac.ErrNotFound
	}
	return m.Role, nil
}
func (f *fakeRBACStore) IsTeamOwner(ctx context.Context, teamID, userID string) (bool, error) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	m, ok := f.store.members[teamID+":"+userID]
	if !ok {
		return false, nil
	}
	return m.Role == team.RoleOwner, nil
}
func (f *fakeRBACStore) GetAgentMemberRole(ctx context.Context, agentID, userID string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) GetAgentTeamID(ctx context.Context, agentID string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) ResolveAgent(ctx context.Context, p rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{}, rbac.ErrNotFound
}

// newTestHandler wires a handler against in-memory fakes and a real RBAC (so
// RequireTeamRole / InvalidateTeam behave as in prod).
func newTestHandler(t *testing.T, store *fakeTeamStore) (*Handler, *rbac.RBAC) {
	t.Helper()
	r := rbac.New(&fakeRBACStore{store: store})
	h := NewHandler(store, r, HandlerConfig{IDGen: func() (string, error) { return "abc123", nil }})
	return h, r
}

// authGroup builds a gin engine with a JWT-shim that injects the caller's
// identity, then registers the team routes on the protected group.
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

func bodyCode(t *testing.T, w *httptest.ResponseRecorder) string {
	var b struct {
		Code string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return b.Code
}

// --- 9.1 Team CRUD handler tests ------------------------------------------

// Scenario: 创建 Team → 创建者自动成为 owner.
func TestCreateTeam_CreatorBecomesOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":"Alpha","description":"d"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.TeamID != "team-abc123" {
		t.Errorf("team_id = %q, want team-abc123", resp.TeamID)
	}
	if resp.Role != team.RoleOwner {
		t.Errorf("role = %q, want owner", resp.Role)
	}
	if resp.MemberCount != 1 {
		t.Errorf("member_count = %d, want 1", resp.MemberCount)
	}
}

// Scenario: 非法 name → 400 invalid_team_name.
func TestCreateTeam_InvalidName(t *testing.T) {
	store := newFakeTeamStore()
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":""}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if code := bodyCode(t, w); code != "invalid_team_name" {
		t.Errorf("code = %q, want invalid_team_name", code)
	}
}

// Scenario: avatar 非 URL → 400 invalid_avatar_url.
func TestCreateTeam_InvalidAvatar(t *testing.T) {
	store := newFakeTeamStore()
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":"X","avatar":"ftp://nope"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if code := bodyCode(t, w); code != "invalid_avatar_url" {
		t.Errorf("code = %q, want invalid_avatar_url", code)
	}
}

// Scenario: avatar 接受上传相对路径 — /api/uploads/abc.png 校验通过且原样落库。
func TestCreateTeam_UploadsAvatarAccepted(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":"Uploads","avatar":"/api/uploads/abc.png"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	// Find the created team row and assert the relative path is stored verbatim.
	var found team.TeamRow
	for _, tr := range store.teams {
		if tr.Name == "Uploads" {
			found = tr
			break
		}
	}
	if found.TeamID == "" {
		t.Fatalf("created team not found in store")
	}
	if found.Avatar != "/api/uploads/abc.png" {
		t.Errorf("stored avatar = %q, want /api/uploads/abc.png", found.Avatar)
	}
}

// Scenario: 同名 Team → 409 team_name_taken（ix_teams_name 冲突）.
func TestCreateTeam_DuplicateName(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	// 先建一个 team-1 "Alpha"
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "Alpha", CreatedBy: "u_alice"}); err != nil {
		t.Fatal(err)
	}

	// 再用同名创建 → 409
	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":"Alpha"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := bodyCode(t, w); code != "team_name_taken" {
		t.Errorf("code = %q, want team_name_taken", code)
	}
}

// Scenario: 不同名 Team → 201（不受同名约束影响）.
func TestCreateTeam_DistinctName(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "Alpha", CreatedBy: "u_alice"}); err != nil {
		t.Fatal(err)
	}

	w := doJSON(t, r, http.MethodPost, "/api/teams", `{"name":"Beta"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
}

// Scenario: List Teams 返回当前用户所属.
func TestListTeams_ReturnsUserTeams(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_alice"}); err != nil {
		t.Fatal(err)
	}

	w := doJSON(t, r, http.MethodGet, "/api/teams", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp team.TeamListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Items) != 1 || resp.Items[0].TeamID != "team-1" {
		t.Errorf("items = %+v, want one team-1", resp.Items)
	}
	if resp.Items[0].Role != team.RoleOwner {
		t.Errorf("role = %q, want owner", resp.Items[0].Role)
	}
}

// Scenario: 非成员访问 GET /api/teams/{tid} → 403 team_role_denied.
func TestGetTeam_NonMemberDenied(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_alice", false)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}

	w := doJSON(t, r, http.MethodGet, "/api/teams/team-1", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if code := bodyCode(t, w); code != "team_role_denied" {
		t.Errorf("code = %q, want team_role_denied", code)
	}
}

// Scenario: owner PATCH 成功，admin PATCH 403.
func TestUpdateTeam_OwnerOK_AdminDenied(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	store.users["u_admin"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(context.Background(), "team-1", "u_admin", team.RoleAdmin); err != nil {
		t.Fatal(err)
	}

	// admin PATCH → 403
	rAdmin := authRouter(h, "u_admin", false)
	w := doJSON(t, rAdmin, http.MethodPatch, "/api/teams/team-1", `{"name":"New"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("admin PATCH status = %d, want 403", w.Code)
	}

	// owner PATCH → 200
	rOwner := authRouter(h, "u_owner", false)
	w = doJSON(t, rOwner, http.MethodPatch, "/api/teams/team-1", `{"name":"New"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("owner PATCH status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Name != "New" {
		t.Errorf("name = %q, want New", resp.Name)
	}
}

// Scenario: PATCH avatar=/api/uploads/abc.png → 200 且原样落库（指针解引用路径）.
func TestUpdateTeam_UploadsAvatarAccepted(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}

	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/team-1", `{"avatar":"/api/uploads/abc.png"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	// Assert the relative path is stored verbatim (PATCH goes through the
	// *req.Avatar pointer dereference path in handler.go).
	if got := store.teams["team-1"].Avatar; got != "/api/uploads/abc.png" {
		t.Errorf("stored avatar = %q, want /api/uploads/abc.png", got)
	}
}

// Scenario: 改名重名 → 409 team_name_taken，响应不泄露原始 DB 错误。
func TestUpdateTeam_DuplicateName(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)

	// team-1 "Alpha"（被 patch 的目标）+ team-2 "Beta"（占用名）。
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "Alpha", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-2", Name: "Beta", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}

	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/team-1", `{"name":"Beta"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if code := bodyCode(t, w); code != "team_name_taken" {
		t.Errorf("code = %q, want team_name_taken", code)
	}
	// The raw DB error (pg error code 23505) must NOT leak into the response.
	if strings.Contains(w.Body.String(), "23505") {
		t.Errorf("response leaks raw DB error code: %s", w.Body.String())
	}
}

// Scenario: 改名为自身当前名 → 200（PG 部分唯一索引允许行与自身相等，不冲突）。
func TestUpdateTeam_RenameToSelfCurrent(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "Alpha", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}

	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/team-1", `{"name":"Alpha"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp team.TeamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Name != "Alpha" {
		t.Errorf("name = %q, want Alpha", resp.Name)
	}
}

// Scenario: 有 Agent 时 DELETE → 409 team_has_agents.
func TestDeleteTeam_HasAgents(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	store.agentCounts["team-1"] = 3

	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodDelete, "/api/teams/team-1", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	if code := bodyCode(t, w); code != "team_has_agents" {
		t.Errorf("code = %q, want team_has_agents", code)
	}
}

// Scenario: 无 Agent 时 DELETE → 204 + 软删除后不可见.
func TestDeleteTeam_SuccessAndInvisible(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)

	w := doJSON(t, r, http.MethodDelete, "/api/teams/team-1", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	// fake store SoftDelete drops the team → list no longer returns it.
	w = doJSON(t, r, http.MethodGet, "/api/teams", "")
	var resp team.TeamListResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Items) != 0 {
		t.Errorf("after delete, items = %d, want 0", len(resp.Items))
	}
}

// --- 9.2 Member handler tests ---------------------------------------------

// Scenario: 加成员后 RBAC 立即生效（invalidate）.
func TestAddMember_InvalidatesCache(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	store.users["u_bob"] = true
	h, rb := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)

	// Prime the RBAC cache: u_bob is NOT a member → 403 on a member-guarded
	// endpoint. (GET /api/teams/:tid/agents is now owned by the agent handler;
	// use the members list — same RequireTeamRole(member+) guard — as the probe.)
	w := doJSON(t, r, http.MethodGet, "/api/teams/team-1/members", "")
	_ = w // owner listing is fine; the relevant prime is below via members endpoint guard
	w = doJSON(t, authRouter(h, "u_bob", false), http.MethodGet, "/api/teams/team-1/members", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("pre-add u_bob members status = %d, want 403", w.Code)
	}

	// Owner adds u_bob as member.
	w = doJSON(t, r, http.MethodPost, "/api/teams/team-1/members", `{"user_id":"u_bob","role":"member"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("add member status = %d, want 201; body=%s", w.Code, w.Body.String())
	}

	// u_bob now passes RequireTeamRole(member) immediately — the handler called
	// InvalidateTeam so the cached "not a member" entry was dropped.
	w = doJSON(t, authRouter(h, "u_bob", false), http.MethodGet, "/api/teams/team-1/members", "")
	if w.Code != http.StatusOK {
		t.Errorf("post-add u_bob members status = %d, want 200 (invalidate took effect)", w.Code)
	}
	_ = rb
}

// Scenario: admin 加成员时提交 role=owner → 403 cannot_grant_owner.
func TestAddMember_CannotGrantOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	store.users["u_bob"] = true
	h, _ := newTestHandler(t, store)

	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPost, "/api/teams/team-1/members", `{"user_id":"u_bob","role":"owner"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if code := bodyCode(t, w); code != "cannot_grant_owner" {
		t.Errorf("code = %q, want cannot_grant_owner", code)
	}
}

// Scenario: 添加不存在的用户 → 404 target_user_not_found.
func TestAddMember_TargetUserNotFound(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPost, "/api/teams/team-1/members", `{"user_id":"u_ghost","role":"member"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if code := bodyCode(t, w); code != "target_user_not_found" {
		t.Errorf("code = %q, want target_user_not_found", code)
	}
}

// Scenario: 重复加成员 → 409 member_exists.
func TestAddMember_AlreadyMember(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	store.users["u_bob"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(context.Background(), "team-1", "u_bob", team.RoleMember); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPost, "/api/teams/team-1/members", `{"user_id":"u_bob","role":"member"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	if code := bodyCode(t, w); code != "member_exists" {
		t.Errorf("code = %q, want member_exists", code)
	}
}

// Scenario: 降级最后一个 owner → 409 last_owner.
func TestUpdateMember_LastOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/team-1/members/u_owner", `{"role":"member"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	if code := bodyCode(t, w); code != "last_owner" {
		t.Errorf("code = %q, want last_owner", code)
	}
}

// Scenario: admin 删 owner → 403 cannot_remove_owner.
func TestRemoveMember_AdminCannotRemoveOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	store.users["u_admin"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(context.Background(), "team-1", "u_admin", team.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	// Two owners so last_owner does NOT fire; the guard that matters is admin-vs-owner.
	if err := store.AddTeamMember(context.Background(), "team-1", "u_owner2", team.RoleOwner); err != nil {
		t.Fatal(err)
	}
	store.users["u_owner2"] = true

	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodDelete, "/api/teams/team-1/members/u_owner2", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if code := bodyCode(t, w); code != "cannot_remove_owner" {
		t.Errorf("code = %q, want cannot_remove_owner", code)
	}
}

// Scenario: owner 删最后一个 owner → 409 last_owner.
func TestRemoveMember_LastOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodDelete, "/api/teams/team-1/members/u_owner", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	if code := bodyCode(t, w); code != "last_owner" {
		t.Errorf("code = %q, want last_owner", code)
	}
}

// --- 9.3 Onboarding handler tests -----------------------------------------

// Scenario: 新用户 has_team=false.
func TestOnboarding_NoTeam(t *testing.T) {
	store := newFakeTeamStore()
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_new", false)

	w := doJSON(t, r, http.MethodGet, "/api/onboarding", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp team.OnboardingResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.HasTeam || resp.TeamCount != 0 || resp.Suggestion != "create_team" {
		t.Errorf("onboarding = %+v, want has_team=false suggestion=create_team", resp)
	}
}

// Scenario: 加入 Team 后 has_team=true.
func TestOnboarding_HasTeam(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_alice"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_alice"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_alice", false)

	w := doJSON(t, r, http.MethodGet, "/api/onboarding", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp team.OnboardingResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.HasTeam || resp.TeamCount != 1 || resp.Suggestion != "ready" {
		t.Errorf("onboarding = %+v, want has_team=true suggestion=ready", resp)
	}
}

// --- Admin endpoint tests -------------------------------------------------

// Scenario: 非 admin 访问 /api/admin/teams → 403 platform_admin_required.
func TestAdminListTeams_NonAdminDenied(t *testing.T) {
	store := newFakeTeamStore()
	h, _ := newTestHandler(t, store)
	r := authRouter(h, "u_plain", false)

	w := doJSON(t, r, http.MethodGet, "/api/admin/teams", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if code := bodyCode(t, w); code != "platform_admin_required" {
		t.Errorf("code = %q, want platform_admin_required", code)
	}
}

// Scenario: 平台 admin 指派新 owner.
func TestAdminAppointOwner(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_admin"] = true
	store.users["u_owner"] = true
	store.users["u_newowner"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_admin", true)

	w := doJSON(t, r, http.MethodPost, "/api/admin/teams/team-1/owner", `{"user_id":"u_newowner"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	// u_newowner is now an owner.
	m, err := store.GetTeamMember(context.Background(), "team-1", "u_newowner")
	if err != nil || m.Role != team.RoleOwner {
		t.Errorf("u_newowner role = %q err=%v, want owner", m.Role, err)
	}
}

// Scenario: admin 指派不存在的用户 → 404 target_user_not_found.
func TestAdminAppointOwner_TargetNotFound(t *testing.T) {
	store := newFakeTeamStore()
	store.users["u_admin"] = true
	store.users["u_owner"] = true
	h, _ := newTestHandler(t, store)
	if _, err := store.CreateTeamWithOwner(context.Background(), team.CreateTeamParams{TeamID: "team-1", Name: "A", CreatedBy: "u_owner"}); err != nil {
		t.Fatal(err)
	}
	r := authRouter(h, "u_admin", true)
	w := doJSON(t, r, http.MethodPost, "/api/admin/teams/team-1/owner", `{"user_id":"u_ghost"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if code := bodyCode(t, w); code != "target_user_not_found" {
		t.Errorf("code = %q, want target_user_not_found", code)
	}
}

// --- Agent list shell -----------------------------------------------------
//
// TestListAgents_Shell verified the placeholder empty-page behavior; the
// endpoint is now owned by internal/agent/handler (add-agent-crud-lifecycle)
// and covered by that package's tests (TestListAgents_*). The URL/middleware/
// error contract is unchanged.
