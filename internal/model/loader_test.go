package model

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// fakeLoaderStore is an in-memory model.Store for loader/handler tests.
type fakeLoaderStore struct {
	mu     sync.Mutex
	models map[string]ModelRow // keyed by id
	agents map[string][]AgentRef
}

func newFakeLoaderStore() *fakeLoaderStore {
	return &fakeLoaderStore{models: map[string]ModelRow{}, agents: map[string][]AgentRef{}}
}

func (s *fakeLoaderStore) CreateModel(_ context.Context, p CreateModelParams) (ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := ModelRow{
		ID: p.ID, TeamID: p.TeamID, Name: p.Name, Provider: p.Provider, ModelName: p.ModelName,
		APIBaseURL: p.APIBaseURL, APIKeyEncrypted: p.APIKeyEncrypted,
		DefaultMaxTokens: p.DefaultMaxTokens, DefaultTemperature: p.DefaultTemperature, DefaultTopP: p.DefaultTopP,
		RateLimitPerMin: p.RateLimitPerMin, MaxTokensPerDay: p.MaxTokensPerDay,
		Enabled: p.Enabled, CreatedBy: p.CreatedBy,
	}
	s.models[p.ID] = row
	return row, nil
}
func (s *fakeLoaderStore) GetModel(_ context.Context, teamID, id string) (ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return ModelRow{}, ErrModelNotFound
	}
	return m, nil
}
func (s *fakeLoaderStore) GetModelByID(_ context.Context, id string) (ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok {
		return ModelRow{}, ErrModelNotFound
	}
	return m, nil
}
func (s *fakeLoaderStore) ListModels(_ context.Context, teamID string) ([]ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ModelRow
	for _, m := range s.models {
		if m.TeamID == teamID {
			out = append(out, m)
		}
	}
	return out, nil
}
func (s *fakeLoaderStore) UpdateModel(_ context.Context, teamID, id string, p UpdateModelParams) (ModelRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return ModelRow{}, ErrModelNotFound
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
func (s *fakeLoaderStore) DeleteModel(_ context.Context, teamID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[id]
	if !ok || m.TeamID != teamID {
		return ErrModelNotFound
	}
	delete(s.models, id)
	return nil
}
func (s *fakeLoaderStore) CountAgentsUsingModel(_ context.Context, modelID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.agents[modelID])), nil
}
func (s *fakeLoaderStore) ListAgentsUsingModel(_ context.Context, modelID string) ([]AgentRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AgentRef, len(s.agents[modelID]))
	copy(out, s.agents[modelID])
	return out, nil
}

// Scenario: 找不到 → ErrModelNotFound。
func TestLoadModel_NotFound(t *testing.T) {
	km := NewKeyManager(testCipher(t))
	l := NewLoader(newFakeLoaderStore(), km)
	_, err := l.LoadModel(context.Background(), "tm-missing")
	if !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("err = %v, want ErrModelNotFound", err)
	}
}

// Scenario: enabled=false → ErrModelDisabled。
func TestLoadModel_Disabled(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-x")
	store.models["tm-1"] = ModelRow{ID: "tm-1", Provider: "stub-loader", APIKeyEncrypted: ct, Enabled: false}
	registerStubProvider(t, "stub-loader")
	l := NewLoader(store, km)
	_, err := l.LoadModel(context.Background(), "tm-1")
	if !errors.Is(err, ErrModelDisabled) {
		t.Fatalf("err = %v, want ErrModelDisabled", err)
	}
}

// Scenario: Provider 未注册 → ErrProviderNotRegistered。
func TestLoadModel_ProviderNotRegistered(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-x")
	store.models["tm-2"] = ModelRow{ID: "tm-2", Provider: "no-such-provider", APIKeyEncrypted: ct, Enabled: true}
	l := NewLoader(store, km)
	_, err := l.LoadModel(context.Background(), "tm-2")
	if !errors.Is(err, ErrProviderNotRegistered) {
		t.Fatalf("err = %v, want ErrProviderNotRegistered", err)
	}
}

// Scenario: 缓存命中——第二次不重新解密/重建。
func TestLoadModel_CacheHit(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-real")
	store.models["tm-3"] = ModelRow{ID: "tm-3", Provider: "stub-cache", APIKeyEncrypted: ct, Enabled: true}
	calls := 0
	factory := func(cfg ProviderConfig) (LLMProvider, error) {
		calls++
		return &noopProvider{}, nil
	}
	RegisterProvider("stub-cache", factory)
	defer unregister("stub-cache")
	l := NewLoader(store, km)

	p1, err := l.LoadModel(context.Background(), "tm-3")
	if err != nil {
		t.Fatalf("first LoadModel: %v", err)
	}
	p2, err := l.LoadModel(context.Background(), "tm-3")
	if err != nil {
		t.Fatalf("second LoadModel: %v", err)
	}
	if p1 != p2 {
		t.Fatal("cache miss: second LoadModel rebuilt the provider")
	}
	if calls != 1 {
		t.Fatalf("factory called %d times, want 1 (cache hit)", calls)
	}
}

// Scenario: Invalidate → 下一次重新加载。
func TestLoadModel_Invalidate(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-real")
	store.models["tm-4"] = ModelRow{ID: "tm-4", Provider: "stub-inv", APIKeyEncrypted: ct, Enabled: true}
	calls := 0
	factory := func(cfg ProviderConfig) (LLMProvider, error) {
		calls++
		return &noopProvider{}, nil
	}
	RegisterProvider("stub-inv", factory)
	defer unregister("stub-inv")
	l := NewLoader(store, km)

	if _, err := l.LoadModel(context.Background(), "tm-4"); err != nil {
		t.Fatalf("first LoadModel: %v", err)
	}
	l.Invalidate("tm-4")
	if _, err := l.LoadModel(context.Background(), "tm-4"); err != nil {
		t.Fatalf("second LoadModel: %v", err)
	}
	if calls != 2 {
		t.Fatalf("factory called %d times, want 2 (invalidate forced rebuild)", calls)
	}
}

// Scenario: 解密失败 → ErrDecryptionFailed。
func TestLoadModel_DecryptionFails(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	store.models["tm-5"] = ModelRow{ID: "tm-5", Provider: "stub-dec", APIKeyEncrypted: "not-valid-ciphertext", Enabled: true}
	registerStubProvider(t, "stub-dec")
	l := NewLoader(store, km)
	_, err := l.LoadModel(context.Background(), "tm-5")
	if !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("err = %v, want ErrDecryptionFailed", err)
	}
}

// registerStubProvider registers a noop factory under name for one test and
// schedules cleanup.
func registerStubProvider(t *testing.T, name string) {
	t.Helper()
	RegisterProvider(name, stubFactory)
	t.Cleanup(func() { unregister(name) })
}
