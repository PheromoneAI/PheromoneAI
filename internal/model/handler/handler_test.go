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

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/team"
)

func init() {
	gin.SetMode(gin.TestMode)
	// Register a stub provider so create/update handlers pass provider
	// validation without depending on the eino-backed builtins.
	model.RegisterProvider("stub-h", func(cfg model.ProviderConfig) (model.LLMProvider, error) {
		return nil, nil // handler never calls Chat in these tests
	})
}

// testCipher builds a 32-byte AES-256 cipher for handler tests (the model
// package's testCipher is not visible across packages).
func testCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

// fakeModelStore mirrors fakeLoaderStore but lives in the handler test package
// so handler tests stay self-contained (the handler only needs model.Store).
type fakeModelStore struct {
	mu     sync.Mutex
	models map[string]model.ModelRow
	agents map[string][]model.AgentRef
}

func newFakeModelStore() *fakeModelStore {
	return &fakeModelStore{models: map[string]model.ModelRow{}, agents: map[string][]model.AgentRef{}}
}

func (s *fakeModelStore) CreateModel(_ context.Context, p model.CreateModelParams) (model.ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := model.ModelRow{
		ID: p.ID, TeamID: p.TeamID, Name: p.Name, Provider: p.Provider, ModelName: p.ModelName,
		APIBaseURL: p.APIBaseURL, APIKeyEncrypted: p.APIKeyEncrypted,
		DefaultMaxTokens: p.DefaultMaxTokens, DefaultTemperature: p.DefaultTemperature, DefaultTopP: p.DefaultTopP,
		RateLimitPerMin: p.RateLimitPerMin, MaxTokensPerDay: p.MaxTokensPerDay,
		Enabled: p.Enabled, CreatedBy: p.CreatedBy,
	}
	s.models[p.ID] = row
	return row, nil
}
func (s *fakeModelStore) GetModel(_ context.Context, teamID, id string) (model.ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return model.ModelRow{}, model.ErrModelNotFound
	}
	return m, nil
}
func (s *fakeModelStore) GetModelByID(_ context.Context, id string) (model.ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok {
		return model.ModelRow{}, model.ErrModelNotFound
	}
	return m, nil
}
func (s *fakeModelStore) ListModels(_ context.Context, teamID string) ([]model.ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.ModelRow
	for _, m := range s.models {
		if m.TeamID == teamID {
			out = append(out, m)
		}
	}
	return out, nil
}
func (s *fakeModelStore) UpdateModel(_ context.Context, teamID, id string, p model.UpdateModelParams) (model.ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return model.ModelRow{}, model.ErrModelNotFound
	}
	if p.Name != nil {
		m.Name = *p.Name
	}
	if p.APIBaseURL != nil {
		m.APIBaseURL = *p.APIBaseURL
	}
	if p.APIKeyEncrypted != nil {
		m.APIKeyEncrypted = *p.APIKeyEncrypted
	}
	if p.DefaultMaxTokens != nil {
		m.DefaultMaxTokens = *p.DefaultMaxTokens
	}
	if p.DefaultTemperature != nil {
		m.DefaultTemperature = *p.DefaultTemperature
	}
	if p.DefaultTopP != nil {
		m.DefaultTopP = *p.DefaultTopP
	}
	if p.RateLimitPerMin != nil {
		m.RateLimitPerMin = *p.RateLimitPerMin
	}
	if p.MaxTokensPerDay != nil {
		m.MaxTokensPerDay = *p.MaxTokensPerDay
	}
	if p.Enabled != nil {
		m.Enabled = *p.Enabled
	}
	s.models[id] = m
	return m, nil
}
func (s *fakeModelStore) DeleteModel(_ context.Context, teamID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return model.ErrModelNotFound
	}
	delete(s.models, id)
	return nil
}
func (s *fakeModelStore) CountAgentsUsingModel(_ context.Context, modelID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.agents[modelID])), nil
}
func (s *fakeModelStore) ListAgentsUsingModel(_ context.Context, modelID string) ([]model.AgentRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.AgentRef, len(s.agents[modelID]))
	copy(out, s.agents[modelID])
	return out, nil
}

// fakeRBACStore satisfies rbac.Store: team role is faked per (team,user).
type fakeRBACStore struct {
	mu    sync.Mutex
	roles map[string]string // key "team:user" -> role
}

func (f *fakeRBACStore) GetTeamMemberRole(_ context.Context, teamID, userID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.roles[teamID+":"+userID]
	if !ok {
		return "", rbac.ErrNotFound
	}
	return r, nil
}
func (f *fakeRBACStore) IsTeamOwner(_ context.Context, teamID, userID string) (bool, error) {
	r, _ := f.GetTeamMemberRole(context.Background(), teamID, userID)
	return r == team.RoleOwner, nil
}
func (f *fakeRBACStore) GetAgentMemberRole(context.Context, string, string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) GetAgentTeamID(context.Context, string) (string, error) {
	return "", rbac.ErrNotFound
}
func (f *fakeRBACStore) ResolveAgent(context.Context, rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return rbac.AgentResolution{}, rbac.ErrNotFound
}

// newTestHandler wires a model handler against in-memory fakes and a real RBAC.
func newTestHandler(t *testing.T, store *fakeModelStore, roles map[string]string) (*Handler, *rbac.RBAC) {
	t.Helper()
	r := rbac.New(&fakeRBACStore{roles: roles})
	km := model.NewKeyManager(testCipher(t))
	loader := model.NewLoader(store, km)
	h := NewHandler(store, r, km, loader, HandlerConfig{IDGen: func() (string, error) { return "abc123", nil }})
	return h, r
}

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

// Scenario: 创建模型 → 列表返回 api_key_preview，不返回明文/密文。
func TestCreateModel_ThenListMasksKey(t *testing.T) {
	store := newFakeModelStore()
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/models",
		`{"name":"Claude","provider":"stub-h","model_name":"claude-sonnet-4-6","api_key":"sk-ant-api03-ABCD"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body=%s", w.Code, w.Body.String())
	}
	var created model.CreateModelResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if created.ID == "" {
		t.Fatal("create returned empty id")
	}
	if created.APIKeyPreview == "" || strings.Contains(created.APIKeyPreview, "ant-api03") {
		t.Fatalf("api_key_preview leaks plaintext: %q", created.APIKeyPreview)
	}

	// List returns masked preview, no api_key / api_key_encrypted.
	w = doJSON(t, r, http.MethodGet, "/api/teams/t1/models", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d", w.Code)
	}
	raw := w.Body.String()
	if strings.Contains(raw, "api_key_encrypted") {
		t.Fatalf("list response leaked api_key_encrypted: %s", raw)
	}
	if strings.Contains(raw, "sk-ant-api03-ABCD") {
		t.Fatalf("list response leaked plaintext key: %s", raw)
	}
	var list struct {
		Items []model.ModelResponse `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("list items = %d, want 1", len(list.Items))
	}
	if list.Items[0].APIKeyPreview == "" {
		t.Fatal("list item missing api_key_preview")
	}
}

// Scenario: 非 Admin 创建模型 403。
func TestCreateModel_NonAdminDenied(t *testing.T) {
	store := newFakeModelStore()
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_mem": team.RoleMember})
	r := authRouter(h, "u_mem", false)
	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/models",
		`{"name":"X","provider":"stub-h","model_name":"m","api_key":"sk-12345678"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if c := errCode(t, w); c != "team_role_denied" {
		t.Fatalf("code = %q, want team_role_denied", c)
	}
}

// Scenario: 无效 provider 400 invalid_provider。
func TestCreateModel_InvalidProvider(t *testing.T) {
	store := newFakeModelStore()
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodPost, "/api/teams/t1/models",
		`{"name":"X","provider":"nope","model_name":"m","api_key":"sk-12345678"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w); c != "invalid_provider" {
		t.Fatalf("code = %q, want invalid_provider", c)
	}
}

// Scenario: 修改 api_key → 解密后能拿到新明文。
func TestUpdateModel_RotateKey(t *testing.T) {
	store := newFakeModelStore()
	km := model.NewKeyManager(testCipher(t))
	// Seed a model with an old key.
	oldCT, _ := km.EncryptAPIKey("sk-old-12345678")
	store.models["tm-1"] = model.ModelRow{ID: "tm-1", TeamID: "t1", Name: "C", Provider: "stub-h", APIKeyEncrypted: oldCT, Enabled: true}

	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)

	w := doJSON(t, r, http.MethodPatch, "/api/teams/t1/models/tm-1",
		`{"api_key":"sk-new-87654321"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp model.ModelResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Preview should reflect the NEW key (sk-new…4321).
	if !strings.HasPrefix(resp.APIKeyPreview, "sk-") {
		t.Fatalf("preview = %q, want sk-…4321", resp.APIKeyPreview)
	}
	if !strings.HasSuffix(resp.APIKeyPreview, "4321") {
		t.Fatalf("preview = %q, want new key suffix 4321", resp.APIKeyPreview)
	}

	// Decrypt the stored ciphertext directly to prove it is the new key.
	plain, err := km.DecryptAPIKey(store.models["tm-1"].APIKeyEncrypted)
	if err != nil {
		t.Fatalf("decrypt stored: %v", err)
	}
	if plain != "sk-new-87654321" {
		t.Fatalf("stored key = %q, want sk-new-87654321", plain)
	}
}

// Scenario: PATCH 含 provider → 400 provider_immutable。
func TestUpdateModel_ProviderImmutable(t *testing.T) {
	store := newFakeModelStore()
	store.models["tm-2"] = model.ModelRow{ID: "tm-2", TeamID: "t1", Name: "C", Provider: "stub-h", Enabled: true}
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/t1/models/tm-2", `{"provider":"openai"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if c := errCode(t, w); c != "provider_immutable" {
		t.Fatalf("code = %q, want provider_immutable", c)
	}
}

// Scenario: 删除有引用模型 409 model_in_use。
func TestDeleteModel_InUse(t *testing.T) {
	store := newFakeModelStore()
	store.models["tm-3"] = model.ModelRow{ID: "tm-3", TeamID: "t1", Name: "C", Provider: "stub-h", Enabled: true}
	store.agents["tm-3"] = []model.AgentRef{{AgentID: "agent-1", Name: "writer"}}
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodDelete, "/api/teams/t1/models/tm-3", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	if c := errCode(t, w); c != "model_in_use" {
		t.Fatalf("code = %q, want model_in_use", c)
	}
	// body should list the referencing agent.
	if !strings.Contains(w.Body.String(), "writer") {
		t.Fatalf("409 body missing agent name: %s", w.Body.String())
	}
}

// Scenario: 删除无引用模型 204。
func TestDeleteModel_Success(t *testing.T) {
	store := newFakeModelStore()
	store.models["tm-4"] = model.ModelRow{ID: "tm-4", TeamID: "t1", Name: "C", Provider: "stub-h", Enabled: true}
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodDelete, "/api/teams/t1/models/tm-4", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if _, ok := store.models["tm-4"]; ok {
		t.Fatal("model not deleted from store")
	}
}

// Scenario: GET 单个模型（经 list 已覆盖脱敏；此处覆盖 not-found 路径走 PATCH 404）。
func TestUpdateModel_NotFound(t *testing.T) {
	store := newFakeModelStore()
	h, _ := newTestHandler(t, store, map[string]string{"t1:u_admin": team.RoleAdmin})
	r := authRouter(h, "u_admin", false)
	w := doJSON(t, r, http.MethodPatch, "/api/teams/t1/models/tm-missing", `{"name":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if c := errCode(t, w); c != "model_not_found" {
		t.Fatalf("code = %q, want model_not_found", c)
	}
}
