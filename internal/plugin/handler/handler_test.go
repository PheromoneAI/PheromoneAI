package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

func init() { gin.SetMode(gin.TestMode) }

// --- fakes ----------------------------------------------------------------

type fakeStore struct {
	mu            sync.Mutex
	skills        map[string]plugin.SkillRow
	mcps          map[string]plugin.MCPServerRow
	agentSkills   map[string][]string // agentID -> skillIDs
	agentMCPs     map[string][]plugin.AgentMCPLink
	toolGroups    map[string][]string // agentID -> groups
	toolGroupsSet map[string]bool     // agentID -> set?
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		skills: map[string]plugin.SkillRow{}, mcps: map[string]plugin.MCPServerRow{},
		agentSkills: map[string][]string{}, agentMCPs: map[string][]plugin.AgentMCPLink{},
		toolGroups: map[string][]string{}, toolGroupsSet: map[string]bool{},
	}
}

func (s *fakeStore) CreateSkill(_ context.Context, p plugin.CreateSkillParams) (plugin.SkillRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := plugin.SkillRow{
		SkillID: p.SkillID, Name: p.Name, Description: p.Description, Version: p.Version,
		SkillSource: p.SkillSource, StorageURL: p.StorageURL, StorageSize: p.StorageSize,
		StorageSHA256: p.StorageSHA256, AllowedTools: p.AllowedTools, Enabled: p.Enabled,
		Status: p.Status, CreatedBy: p.CreatedBy,
	}
	s.skills[p.SkillID] = row
	return row, nil
}
func (s *fakeStore) GetSkill(_ context.Context, id string) (plugin.SkillRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.skills[id]
	if !ok {
		return plugin.SkillRow{}, plugin.ErrSkillNotFound
	}
	return r, nil
}
func (s *fakeStore) GetSkillByName(_ context.Context, name string) (plugin.SkillRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.skills {
		if r.Name == name {
			return r, nil
		}
	}
	return plugin.SkillRow{}, plugin.ErrSkillNotFound
}
func (s *fakeStore) ListSkills(_ context.Context, _ plugin.ListScope, _ string) ([]plugin.SkillRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]plugin.SkillRow, 0, len(s.skills))
	for _, r := range s.skills {
		out = append(out, r)
	}
	return out, nil
}
func (s *fakeStore) UpdateSkill(_ context.Context, id string, p plugin.UpdateSkillParams) (plugin.SkillRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.skills[id]
	if !ok {
		return plugin.SkillRow{}, plugin.ErrSkillNotFound
	}
	if p.Description != nil {
		r.Description = *p.Description
	}
	if p.Version != nil {
		r.Version = *p.Version
	}
	if p.Enabled != nil {
		r.Enabled = *p.Enabled
	}
	if p.StorageURL != nil {
		r.StorageURL = *p.StorageURL
	}
	s.skills[id] = r
	return r, nil
}
func (s *fakeStore) DeleteSkill(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.skills, id)
	return nil
}
func (s *fakeStore) CountAgentSkills(_ context.Context, skillID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, ids := range s.agentSkills {
		for _, id := range ids {
			if id == skillID {
				n++
			}
		}
	}
	return n, nil
}
func (s *fakeStore) ListAgentsUsingSkill(_ context.Context, skillID string) ([]plugin.AgentRef, error) {
	return []plugin.AgentRef{{AgentID: "agent-x", Name: "x"}}, nil
}
func (s *fakeStore) DeleteAgentSkills(_ context.Context, skillID string) error { return nil }
func (s *fakeStore) ReviewSkill(_ context.Context, id, _, action, _ string) (plugin.SkillRow, error) {
	row, err := s.GetSkill(context.Background(), id)
	if err != nil {
		return plugin.SkillRow{}, err
	}
	switch action {
	case "approve":
		row.Status = plugin.StatusPublished
	case "reject":
		row.Status = plugin.StatusRejected
	}
	return row, nil
}
func (s *fakeStore) SetSkillVisibility(_ context.Context, id string, enabled bool) (plugin.SkillRow, error) {
	row, err := s.GetSkill(context.Background(), id)
	if err != nil {
		return plugin.SkillRow{}, err
	}
	row.Enabled = enabled
	return row, nil
}
func (s *fakeStore) CreateMCPServer(_ context.Context, p plugin.CreateMCPServerParams) (plugin.MCPServerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := plugin.MCPServerRow{
		McpServerID: p.McpServerID, Name: p.Name, Description: p.Description,
		TransportType: p.TransportType, Command: p.Command, Args: p.Args, Env: p.Env,
		ServerURL: p.ServerURL, Headers: p.Headers, CallbackEnabled: p.CallbackEnabled,
		CallbackParam: p.CallbackParam, ToolSearchEnabled: p.ToolSearchEnabled, Enabled: p.Enabled,
		Status: p.Status, CreatedBy: p.CreatedBy,
	}
	s.mcps[p.McpServerID] = row
	return row, nil
}
func (s *fakeStore) GetMCPServer(_ context.Context, id string) (plugin.MCPServerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.mcps[id]
	if !ok {
		return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
	}
	return r, nil
}
func (s *fakeStore) GetMCPServerByName(_ context.Context, name string) (plugin.MCPServerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.mcps {
		if r.Name == name {
			return r, nil
		}
	}
	return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
}
func (s *fakeStore) ListMCPServers(_ context.Context, _ plugin.ListScope, _ string) ([]plugin.MCPServerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]plugin.MCPServerRow, 0, len(s.mcps))
	for _, r := range s.mcps {
		out = append(out, r)
	}
	return out, nil
}
func (s *fakeStore) UpdateMCPServer(_ context.Context, id string, p plugin.UpdateMCPServerParams) (plugin.MCPServerRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.mcps[id]
	if !ok {
		return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
	}
	if p.Headers != nil {
		r.Headers = *p.Headers
	}
	if p.Enabled != nil {
		r.Enabled = *p.Enabled
	}
	if p.TransportType != nil {
		r.TransportType = *p.TransportType
	}
	s.mcps[id] = r
	return r, nil
}
func (s *fakeStore) DeleteMCPServer(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mcps, id)
	return nil
}
func (s *fakeStore) CountAgentMCPServers(_ context.Context, mcpID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, links := range s.agentMCPs {
		for _, l := range links {
			if l.McpServerID == mcpID {
				n++
			}
		}
	}
	return n, nil
}
func (s *fakeStore) ListAgentsUsingMCPServer(_ context.Context, mcpID string) ([]plugin.AgentRef, error) {
	return []plugin.AgentRef{{AgentID: "agent-x", Name: "x"}}, nil
}
func (s *fakeStore) DeleteAgentMCPServers(_ context.Context, mcpID string) error { return nil }
func (s *fakeStore) ReviewMCPServer(_ context.Context, id, _, action, _ string) (plugin.MCPServerRow, error) {
	row, err := s.GetMCPServer(context.Background(), id)
	if err != nil {
		return plugin.MCPServerRow{}, err
	}
	switch action {
	case "approve":
		row.Status = plugin.StatusPublished
	case "reject":
		row.Status = plugin.StatusRejected
	}
	return row, nil
}
func (s *fakeStore) SetMCPVisibility(_ context.Context, id string, enabled bool) (plugin.MCPServerRow, error) {
	row, err := s.GetMCPServer(context.Background(), id)
	if err != nil {
		return plugin.MCPServerRow{}, err
	}
	row.Enabled = enabled
	return row, nil
}
func (s *fakeStore) ReplaceAgentSkills(_ context.Context, agentID string, skillIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agentSkills[agentID] = skillIDs
	return nil
}
func (s *fakeStore) ReplaceAgentMCPServers(_ context.Context, agentID string, links []plugin.AgentMCPLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agentMCPs[agentID] = links
	return nil
}
func (s *fakeStore) ListEnabledSkillsForAgent(_ context.Context, _ string) ([]plugin.SkillRow, error) {
	return nil, nil
}
func (s *fakeStore) ListEnabledMCPServersForAgent(_ context.Context, _ string) ([]plugin.MCPServerRow, error) {
	return nil, nil
}
func (s *fakeStore) GetAgentToolGroups(_ context.Context, agentID string) ([]string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolGroups[agentID], s.toolGroupsSet[agentID], nil
}
func (s *fakeStore) UpdateAgentToolGroups(_ context.Context, agentID string, groups []string, set bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.toolGroups[agentID] = groups
	s.toolGroupsSet[agentID] = set
	return nil
}

// fakeObjectStore (handler package) — in-memory.
type fakeObjectStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newFakeObjectStore() *fakeObjectStore { return &fakeObjectStore{data: map[string][]byte{}} }
func (s *fakeObjectStore) Put(_ context.Context, _, key string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(data))
	copy(cp, data)
	s.data[key] = cp
	return "s3://skills/" + key, nil
}
func (s *fakeObjectStore) Get(_ context.Context, u string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// s3://skills/{key}
	key := strings.TrimPrefix(u, "s3://skills/")
	d, ok := s.data[key]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := make([]byte, len(d))
	copy(cp, d)
	return cp, nil
}
func (s *fakeObjectStore) Delete(_ context.Context, u string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, strings.TrimPrefix(u, "s3://skills/"))
	return nil
}

// fakeRBACStore resolves a fixed name→id and admits any role.
type fakeRBACStore struct {
	agentID string
	teamID  string
}

func (s *fakeRBACStore) GetTeamMemberRole(_ context.Context, _, _ string) (string, error) {
	return rbac.TeamRoleOwner, nil
}
func (s *fakeRBACStore) IsTeamOwner(_ context.Context, _, _ string) (bool, error) { return true, nil }
func (s *fakeRBACStore) GetAgentMemberRole(_ context.Context, _, _ string) (string, error) {
	return rbac.AgentRoleAdmin, nil
}
func (s *fakeRBACStore) GetAgentTeamID(_ context.Context, agentID string) (string, error) {
	return s.teamID, nil
}
func (s *fakeRBACStore) ResolveAgent(_ context.Context, p rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{AgentID: s.agentID, TeamID: s.teamID}, nil
}

// newTestHandler builds a handler with fakes + deterministic id gens.
func newTestHandler(t *testing.T, isAdmin bool) (*Handler, *fakeStore, *fakeObjectStore) {
	t.Helper()
	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	store := newFakeStore()
	os := newFakeObjectStore()
	rbacStore := &fakeRBACStore{agentID: "agent-1", teamID: "t1"}
	r := rbac.New(rbacStore)
	h := NewHandler(store, r, rbacStore, os, cipher, nil, nil, HandlerConfig{
		SkillIDGen: func() (string, error) { return "abc123", nil },
		MCPIDGen:   func() (string, error) { return "mcp999", nil },
	})
	return h, store, os
}

// router builds an engine injecting the caller's identity.
func router(h *Handler, userID string, isAdmin bool) *gin.Engine {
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

// multipartSkillBody builds a multipart body with a skill_md file + form fields.
func multipartSkillBody(t *testing.T, fields map[string]string, fileName, fileContent string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if fileContent != "" {
		fw, err := w.CreateFormFile("skill_md", fileName)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		fw.Write([]byte(fileContent))
	}
	w.Close()
	return body, w.FormDataContentType()
}

func doReq(t *testing.T, h http.Handler, method, path, ctype string, body *bytes.Buffer) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != nil {
		req = httptest.NewRequestWithContext(context.Background(), method, path, body)
	} else {
		req = httptest.NewRequestWithContext(context.Background(), method, path, nil)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func errCode(t *testing.T, body []byte) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal body %q: %v", body, err)
	}
	c, _ := m["error"].(string)
	return c
}

// --- Skill tests ----------------------------------------------------------

// Scenario: 上传合法 SKILL.md → 201 + skill_id。
func TestCreateSkill_OK(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	md := "---\nname: writer\ndescription: writes\n---\nbody"
	body, ct := multipartSkillBody(t, map[string]string{"name": "writer"}, "SKILL.md", md)
	w := doReq(t, r, http.MethodPost, "/api/skills", ct, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp plugin.CreateSkillResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.SkillID == "" {
		t.Fatal("empty skill_id")
	}
	if _, ok := store.skills[resp.SkillID]; !ok {
		t.Fatal("skill not stored")
	}
}

// Scenario: 上传 > 1MB → 413 skill_too_large。
func TestCreateSkill_TooLarge(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	big := strings.Repeat("a", plugin.SkillMaxBytes+1)
	body, ct := multipartSkillBody(t, map[string]string{"name": "big"}, "SKILL.md", big)
	w := doReq(t, r, http.MethodPost, "/api/skills", ct, body)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "skill_too_large" {
		t.Fatalf("error = %q, want skill_too_large", c)
	}
}

// Scenario: SKILL.md 缺 frontmatter → 400 skill_invalid。
func TestCreateSkill_MissingFrontmatter(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, ct := multipartSkillBody(t, map[string]string{"name": "nofm"}, "SKILL.md", "# no frontmatter here")
	w := doReq(t, r, http.MethodPost, "/api/skills", ct, body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "skill_invalid" {
		t.Fatalf("error = %q, want skill_invalid", c)
	}
}

// Scenario: 平台 Admin 上传 → source=builtin；普通用户 → source=organization + created_by。
func TestCreateSkill_SourceByAdmin(t *testing.T) {
	// Admin → builtin.
	h1, store1, _ := newTestHandler(t, true)
	r1 := router(h1, "u_admin", true)
	body, ct := multipartSkillBody(t, map[string]string{"name": "b1"}, "SKILL.md", "---\nname: b1\ndescription: d\n---\nx")
	w := doReq(t, r1, http.MethodPost, "/api/skills", ct, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin upload: %d", w.Code)
	}
	for _, row := range store1.skills {
		if row.SkillSource != plugin.SkillSourceBuiltin {
			t.Fatalf("admin skill source = %q, want builtin", row.SkillSource)
		}
		if row.Status != plugin.StatusPublished {
			t.Fatalf("admin skill status = %q, want published", row.Status)
		}
		if row.CreatedBy != nil {
			t.Fatal("builtin skill should have nil created_by")
		}
	}

	// Non-admin → organization + created_by + pending.
	h2, store2, _ := newTestHandler(t, false)
	r2 := router(h2, "u_alice", false)
	body2, ct2 := multipartSkillBody(t, map[string]string{"name": "o1"}, "SKILL.md", "---\nname: o1\ndescription: d\n---\nx")
	w2 := doReq(t, r2, http.MethodPost, "/api/skills", ct2, body2)
	if w2.Code != http.StatusCreated {
		t.Fatalf("org upload: %d", w2.Code)
	}
	for _, row := range store2.skills {
		if row.SkillSource != plugin.SkillSourceOrganization {
			t.Fatalf("org skill source = %q, want organization", row.SkillSource)
		}
		if row.Status != plugin.StatusPending {
			t.Fatalf("org skill status = %q, want pending", row.Status)
		}
		if row.CreatedBy == nil || *row.CreatedBy != "u_alice" {
			t.Fatalf("org skill created_by = %v, want u_alice", row.CreatedBy)
		}
	}
}

// Scenario: getSkill 返回 content（从 ObjectStore 拉取）。
func TestGetSkill_ReturnsContent(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, ct := multipartSkillBody(t, map[string]string{"name": "s1"}, "SKILL.md", "---\nname: s1\ndescription: d\n---\nhello world")
	w := doReq(t, r, http.MethodPost, "/api/skills", ct, body)
	var created plugin.CreateSkillResponse
	json.Unmarshal(w.Body.Bytes(), &created)

	w2 := doReq(t, r, http.MethodGet, "/api/skills/"+created.SkillID, "", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("get: %d", w2.Code)
	}
	var detail plugin.SkillDetailResponse
	json.Unmarshal(w2.Body.Bytes(), &detail)
	if !strings.Contains(detail.Content, "hello world") {
		t.Fatalf("content = %q, want to contain 'hello world'", detail.Content)
	}
	_ = store
}

// Scenario: deleteSkill 有引用 → 409 resource_in_use；force → 204。
func TestDeleteSkill_InUse(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	// Seed a skill directly.
	store.skills["skl-1"] = plugin.SkillRow{SkillID: "skl-1", Name: "s1", StorageURL: "s3://skills/skl-1/SKILL.md"}
	store.agentSkills["agent-x"] = []string{"skl-1"}

	w := doReq(t, r, http.MethodDelete, "/api/skills/skl-1", "", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "resource_in_use" {
		t.Fatalf("error = %q, want resource_in_use", c)
	}
	// force (admin) → 204.
	w2 := doReq(t, r, http.MethodDelete, "/api/skills/skl-1?force=true", "", nil)
	if w2.Code != http.StatusNoContent {
		t.Fatalf("force status = %d, want 204", w2.Code)
	}
}

// --- MCP tests ------------------------------------------------------------

// Scenario: POST MCP with sensitive headers → 落库为加密 ciphertext，非白名单明文。
func TestCreateMCPServer_EncryptsHeaders(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, _ := json.Marshal(plugin.CreateMCPServerRequest{
		Name: "weather", TransportType: plugin.TransportSSE,
		ServerURL: ptrString("https://mcp.example.com/sse"),
		Headers: map[string]any{
			"Authorization": "Bearer secret-token",
			"Content-Type":  "application/json",
		},
	})
	w := doReq(t, r, http.MethodPost, "/api/mcp-servers", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp plugin.CreateMCPServerResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	row := store.mcps[resp.McpServerID]
	auth := row.Headers["Authorization"].(map[string]any)
	if marked, _ := auth[plugin.EncryptedMarker].(bool); !marked {
		t.Fatal("Authorization header not marked encrypted")
	}
	if _, ok := auth["value"].(string); !ok {
		t.Fatal("encrypted value missing")
	}
	if auth["value"] == "Bearer secret-token" {
		t.Fatal("Authorization stored as plaintext")
	}
	if row.Headers["Content-Type"] != "application/json" {
		t.Fatal("non-whitelist header should be plaintext")
	}
}

// Scenario: POST MCP 非 platform admin → 201 pending（写权限放开，admin 直发 published）。
func TestCreateMCPServer_NonAdminPending(t *testing.T) {
	h, store, _ := newTestHandler(t, false)
	r := router(h, "u_alice", false)
	body, _ := json.Marshal(plugin.CreateMCPServerRequest{Name: "x", TransportType: plugin.TransportStdio, Command: ptrString("run")})
	w := doReq(t, r, http.MethodPost, "/api/mcp-servers", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var resp plugin.CreateMCPServerResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	row := store.mcps[resp.McpServerID]
	if row.Status != plugin.StatusPending {
		t.Fatalf("non-admin upload status = %q, want pending", row.Status)
	}
	if row.CreatedBy == nil || *row.CreatedBy != "u_alice" {
		t.Fatalf("non-admin created_by = %v, want u_alice", row.CreatedBy)
	}

	// Admin upload → published.
	h2, store2, _ := newTestHandler(t, true)
	r2 := router(h2, "u_admin", true)
	body2, _ := json.Marshal(plugin.CreateMCPServerRequest{Name: "y", TransportType: plugin.TransportStdio, Command: ptrString("run")})
	w2 := doReq(t, r2, http.MethodPost, "/api/mcp-servers", "application/json", bytes.NewBuffer(body2))
	if w2.Code != http.StatusCreated {
		t.Fatalf("admin upload status = %d, want 201", w2.Code)
	}
	for _, row := range store2.mcps {
		if row.Status != plugin.StatusPublished {
			t.Fatalf("admin upload status = %q, want published", row.Status)
		}
	}
}

// Scenario: POST MCP 非法 transport → 400 invalid_transport_config。
func TestCreateMCPServer_InvalidTransport(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, _ := json.Marshal(plugin.CreateMCPServerRequest{Name: "x", TransportType: "bogus"})
	w := doReq(t, r, http.MethodPost, "/api/mcp-servers", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "invalid_transport_config" {
		t.Fatalf("error = %q, want invalid_transport_config", c)
	}
}

// Scenario: POST MCP sse 无 server_url → 400 invalid_transport_config。
func TestCreateMCPServer_SSEMissingURL(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, _ := json.Marshal(plugin.CreateMCPServerRequest{Name: "x", TransportType: plugin.TransportSSE})
	w := doReq(t, r, http.MethodPost, "/api/mcp-servers", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "invalid_transport_config" {
		t.Fatalf("error = %q, want invalid_transport_config", c)
	}
}

// Scenario: getMCPServer 响应剥离敏感 header（<redacted>）。
func TestGetMCPServer_StripsSensitiveHeaders(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	store.mcps["mcp-1"] = plugin.MCPServerRow{
		McpServerID: "mcp-1", Name: "x", TransportType: plugin.TransportStdio,
		Headers: map[string]any{"Authorization": "should-not-leak", "Content-Type": "application/json"},
	}
	w := doReq(t, r, http.MethodGet, "/api/mcp-servers/mcp-1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d", w.Code)
	}
	var resp plugin.MCPServerResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Headers["Authorization"] != "<redacted>" {
		t.Fatalf("Authorization = %v, want <redacted>", resp.Headers["Authorization"])
	}
	if resp.Headers["Content-Type"] != "application/json" {
		t.Fatal("non-sensitive header should pass through")
	}
}

// --- Agent capability tests ----------------------------------------------

// Scenario: PUT skills 全量替换 + 校验 skill 存在；不存在 → skill_not_found。
func TestPutAgentSkills_NotFound(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, _ := json.Marshal(plugin.PutAgentSkillsRequest{"skl-missing"})
	w := doReq(t, r, http.MethodPut, "/api/teams/t1/agents/writer/skills", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	// resolveAgentID returns agent-1; skill check fails → skill_not_found.
	if c := errCode(t, w.Body.Bytes()); c != "skill_not_found" {
		t.Fatalf("error = %q, want skill_not_found", c)
	}
}

// Scenario: PUT skills 成功 → 204 + 关联写入。
func TestPutAgentSkills_OK(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	store.skills["skl-1"] = plugin.SkillRow{SkillID: "skl-1", Name: "s1", Enabled: true, Status: plugin.StatusPublished}
	body, _ := json.Marshal(plugin.PutAgentSkillsRequest{"skl-1"})
	w := doReq(t, r, http.MethodPut, "/api/teams/t1/agents/writer/skills", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body=%s", w.Code, w.Body.String())
	}
	if len(store.agentSkills["agent-1"]) != 1 || store.agentSkills["agent-1"][0] != "skl-1" {
		t.Fatalf("agentSkills = %v, want [skl-1]", store.agentSkills["agent-1"])
	}
}

// Scenario: PATCH tool-groups 含未注册组 → 400 tool_group_unknown。
func TestPatchToolGroups_Unknown(t *testing.T) {
	h, _, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	// No groups registered → "web" is unknown.
	groups := []string{"web"}
	body, _ := json.Marshal(plugin.PatchAgentToolGroupsRequest{ToolGroups: &groups})
	w := doReq(t, r, http.MethodPatch, "/api/teams/t1/agents/writer/tool-groups", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "tool_group_unknown" {
		t.Fatalf("error = %q, want tool_group_unknown", c)
	}
}

// Scenario: PATCH tool-groups null → 清空为 NULL（set=false）。
func TestPatchToolGroups_NullClears(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	r := router(h, "u_admin", true)
	body, _ := json.Marshal(plugin.PatchAgentToolGroupsRequest{ToolGroups: nil})
	w := doReq(t, r, http.MethodPatch, "/api/teams/t1/agents/writer/tool-groups", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if store.toolGroupsSet["agent-1"] != false {
		t.Fatal("null should set set=false (NULL → all groups)")
	}
}

func ptrString(s string) *string { return &s }

// keep httperr import referenced for the test helper error mapping.
var _ = httperr.ErrNotFound

// --- §3.7 review / visibility / admin-full tests ---

// Scenario: 非 admin GET 别人的 pending skill → 404；本人 GET 自己的 pending → 200；
// admin GET 任意 pending → 200。
func TestGetSkill_VisibilityMatrix(t *testing.T) {
	h, store, os := newTestHandler(t, false)
	alice := "u_alice"
	store.skills["sk_pen"] = plugin.SkillRow{
		SkillID: "sk_pen", Name: "pen", SkillSource: plugin.SkillSourceOrganization,
		StorageURL: "s3://skills/sk_pen/SKILL.md", Enabled: true, Status: plugin.StatusPending, CreatedBy: &alice,
	}
	os.data["sk_pen/SKILL.md"] = []byte("body")

	// Bob (non-admin, not creator) → 404.
	rBob := router(h, "u_bob", false)
	w := doReq(t, rBob, http.MethodGet, "/api/skills/sk_pen", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("bob GET pending = %d, want 404", w.Code)
	}

	// Alice (creator) → 200.
	rAlice := router(h, "u_alice", false)
	w = doReq(t, rAlice, http.MethodGet, "/api/skills/sk_pen", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("alice GET own pending = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	// Admin → 200.
	rAdmin := router(h, "u_admin", true)
	w = doReq(t, rAdmin, http.MethodGet, "/api/skills/sk_pen", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin GET pending = %d, want 200", w.Code)
	}
}

// Scenario: admin review approve/reject/invalid_state。
func TestAdminReviewSkill(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	store.skills["sk1"] = plugin.SkillRow{SkillID: "sk1", Name: "s1", Status: plugin.StatusPending}
	store.skills["sk2"] = plugin.SkillRow{SkillID: "sk2", Name: "s2", Status: plugin.StatusPublished}
	r := router(h, "u_admin", true)

	// approve pending → 200 published.
	body, _ := json.Marshal(plugin.ReviewRequest{Action: "approve"})
	w := doReq(t, r, http.MethodPost, "/api/admin/skills/sk1/review", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusOK {
		t.Fatalf("approve = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp plugin.SkillResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Status != plugin.StatusPublished {
		t.Fatalf("after approve status = %q, want published", resp.Status)
	}

	// reject pending → 200 rejected.
	store.skills["sk3"] = plugin.SkillRow{SkillID: "sk3", Name: "s3", Status: plugin.StatusPending}
	body, _ = json.Marshal(plugin.ReviewRequest{Action: "reject", Reason: "dangerous"})
	w = doReq(t, r, http.MethodPost, "/api/admin/skills/sk3/review", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusOK {
		t.Fatalf("reject = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Status != plugin.StatusRejected {
		t.Fatalf("after reject status = %q, want rejected", resp.Status)
	}

	// review non-pending → 409 invalid_state.
	body, _ = json.Marshal(plugin.ReviewRequest{Action: "approve"})
	w = doReq(t, r, http.MethodPost, "/api/admin/skills/sk2/review", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusConflict {
		t.Fatalf("review published = %d, want 409", w.Code)
	}
	if c := errCode(t, w.Body.Bytes()); c != "invalid_state" {
		t.Fatalf("error = %q, want invalid_state", c)
	}
}

// Scenario: admin PATCH visibility 下架；非 admin 访问 admin 端点 → 403。
func TestAdminSkillVisibility(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	store.skills["sk1"] = plugin.SkillRow{SkillID: "sk1", Name: "s1", Status: plugin.StatusPublished, Enabled: true}
	r := router(h, "u_admin", true)

	body, _ := json.Marshal(plugin.VisibilityRequest{Enabled: false})
	w := doReq(t, r, http.MethodPatch, "/api/admin/skills/sk1/visibility", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusOK {
		t.Fatalf("visibility = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp plugin.SkillResponse
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Enabled {
		t.Fatal("after disable enabled=true, want false")
	}

	// Non-admin → 403 (RequirePlatformAdmin).
	rNonAdmin := router(h, "u_alice", false)
	w = doReq(t, rNonAdmin, http.MethodPatch, "/api/admin/skills/sk1/visibility", "application/json", bytes.NewBuffer(body))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin visibility = %d, want 403", w.Code)
	}
}

// Scenario: admin GET /mcp-servers/:id/full 返回解密 headers；普通 GET redacted。
func TestAdminGetMCPFull_DecryptsHeaders(t *testing.T) {
	h, store, _ := newTestHandler(t, true)
	// Encrypt a secret header so the cipher can decrypt it.
	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	ct, err := cipher.EncryptString("Bearer secret-token")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	store.mcps["mcp1"] = plugin.MCPServerRow{
		McpServerID: "mcp1", Name: "n", TransportType: plugin.TransportSSE,
		Enabled: true, Status: plugin.StatusPending,
		Headers: map[string]any{
			"Authorization": map[string]any{plugin.EncryptedMarker: true, "value": ct},
			"Content-Type":  "application/json",
		},
	}

	// Public detail (admin) → redacted.
	r := router(h, "u_admin", true)
	w := doReq(t, r, http.MethodGet, "/api/mcp-servers/mcp1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public get = %d", w.Code)
	}
	var pub plugin.MCPServerResponse
	json.Unmarshal(w.Body.Bytes(), &pub)
	if pub.Headers["Authorization"] != "<redacted>" {
		t.Fatalf("public Authorization = %v, want <redacted>", pub.Headers["Authorization"])
	}

	// Admin full → decrypted plaintext in headers_full.
	w = doReq(t, r, http.MethodGet, "/api/admin/mcp-servers/mcp1/full", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin full = %d; body=%s", w.Code, w.Body.String())
	}
	var full plugin.MCPServerFullResponse
	json.Unmarshal(w.Body.Bytes(), &full)
	if full.HeadersFull["Authorization"] != "Bearer secret-token" {
		t.Fatalf("full Authorization = %v, want plaintext", full.HeadersFull["Authorization"])
	}
}
