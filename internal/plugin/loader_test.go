package plugin

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// fakeObjectStore is an in-memory ObjectStore for loader tests.
type fakeObjectStore struct {
	mu   sync.Mutex
	data map[string][]byte
	fail map[string]error // keys that return an error on Get
}

func newFakeObjectStore() *fakeObjectStore {
	return &fakeObjectStore{data: map[string][]byte{}, fail: map[string]error{}}
}

func (s *fakeObjectStore) Put(_ context.Context, _, key string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(data))
	copy(cp, data)
	s.data[key] = cp
	return storageURLForKey(key), nil
}
func (s *fakeObjectStore) Get(_ context.Context, storageURL string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := keyFromStorageURL(storageURL)
	if err, ok := s.fail[key]; ok {
		return nil, err
	}
	d, ok := s.data[key]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := make([]byte, len(d))
	copy(cp, d)
	return cp, nil
}
func (s *fakeObjectStore) Delete(_ context.Context, storageURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, keyFromStorageURL(storageURL))
	return nil
}

func storageURLForKey(key string) string { return "s3://skills/" + key }
func keyFromStorageURL(u string) string {
	_, k, _ := parseStorageURLHelper(u)
	return k
}

// parseStorageURLHelper mirrors storage.parseStorageURL without importing the
// storage package (which would be fine, but keeps the fake self-contained).
func parseStorageURLHelper(raw string) (string, string, error) {
	// minimal s3://bucket/key split
	const prefix = "s3://"
	if len(raw) < len(prefix) || raw[:len(prefix)] != prefix {
		return "", "", errors.New("bad scheme")
	}
	rest := raw[len(prefix):]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			return rest[:i], rest[i+1:], nil
		}
	}
	return "", "", errors.New("no key")
}

// fakeLoaderStore is an in-memory plugin.Store for loader tests.
type fakeLoaderStore struct {
	toolGroups []string
	set        bool
	skills     []SkillRow
	mcps       []MCPServerRow
}

func (s *fakeLoaderStore) GetAgentToolGroups(_ context.Context, _ string) ([]string, bool, error) {
	return s.toolGroups, s.set, nil
}
func (s *fakeLoaderStore) ListEnabledSkillsForAgent(_ context.Context, _ string) ([]SkillRow, error) {
	return s.skills, nil
}
func (s *fakeLoaderStore) ListEnabledMCPServersForAgent(_ context.Context, _ string) ([]MCPServerRow, error) {
	return s.mcps, nil
}

// The remaining Store methods are unused by the loader; stub them.
func (s *fakeLoaderStore) CreateSkill(context.Context, CreateSkillParams) (SkillRow, error) {
	return SkillRow{}, nil
}
func (s *fakeLoaderStore) GetSkill(context.Context, string) (SkillRow, error) {
	return SkillRow{}, ErrSkillNotFound
}
func (s *fakeLoaderStore) GetSkillByName(context.Context, string) (SkillRow, error) {
	return SkillRow{}, ErrSkillNotFound
}
func (s *fakeLoaderStore) ListSkills(context.Context, ListScope, string) ([]SkillRow, error) {
	return nil, nil
}
func (s *fakeLoaderStore) UpdateSkill(context.Context, string, UpdateSkillParams) (SkillRow, error) {
	return SkillRow{}, nil
}
func (s *fakeLoaderStore) DeleteSkill(context.Context, string) error               { return nil }
func (s *fakeLoaderStore) CountAgentSkills(context.Context, string) (int64, error) { return 0, nil }
func (s *fakeLoaderStore) ListAgentsUsingSkill(context.Context, string) ([]AgentRef, error) {
	return nil, nil
}
func (s *fakeLoaderStore) DeleteAgentSkills(context.Context, string) error { return nil }
func (s *fakeLoaderStore) ReviewSkill(context.Context, string, string, string, string) (SkillRow, error) {
	return SkillRow{}, nil
}
func (s *fakeLoaderStore) SetSkillVisibility(context.Context, string, bool) (SkillRow, error) {
	return SkillRow{}, nil
}
func (s *fakeLoaderStore) CreateMCPServer(context.Context, CreateMCPServerParams) (MCPServerRow, error) {
	return MCPServerRow{}, nil
}
func (s *fakeLoaderStore) GetMCPServer(context.Context, string) (MCPServerRow, error) {
	return MCPServerRow{}, ErrMCPNotFound
}
func (s *fakeLoaderStore) GetMCPServerByName(context.Context, string) (MCPServerRow, error) {
	return MCPServerRow{}, ErrMCPNotFound
}
func (s *fakeLoaderStore) ListMCPServers(context.Context, ListScope, string) ([]MCPServerRow, error) {
	return nil, nil
}
func (s *fakeLoaderStore) UpdateMCPServer(context.Context, string, UpdateMCPServerParams) (MCPServerRow, error) {
	return MCPServerRow{}, nil
}
func (s *fakeLoaderStore) DeleteMCPServer(context.Context, string) error               { return nil }
func (s *fakeLoaderStore) CountAgentMCPServers(context.Context, string) (int64, error) { return 0, nil }
func (s *fakeLoaderStore) ListAgentsUsingMCPServer(context.Context, string) ([]AgentRef, error) {
	return nil, nil
}
func (s *fakeLoaderStore) DeleteAgentMCPServers(context.Context, string) error { return nil }
func (s *fakeLoaderStore) ReviewMCPServer(context.Context, string, string, string, string) (MCPServerRow, error) {
	return MCPServerRow{}, nil
}
func (s *fakeLoaderStore) SetMCPVisibility(context.Context, string, bool) (MCPServerRow, error) {
	return MCPServerRow{}, nil
}
func (s *fakeLoaderStore) ReplaceAgentSkills(context.Context, string, []string) error { return nil }
func (s *fakeLoaderStore) ReplaceAgentMCPServers(context.Context, string, []AgentMCPLink) error {
	return nil
}
func (s *fakeLoaderStore) UpdateAgentToolGroups(context.Context, string, []string, bool) error {
	return nil
}

func testLoaderCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

// Scenario: tool_groups = NULL → 加载所有已注册组。
func TestLoadCapabilities_ToolGroupsNull_LoadsAll(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)
	RegisterGroup("web", ToolGroup{Name: "web"})
	RegisterGroup("file", ToolGroup{Name: "file"})

	store := &fakeLoaderStore{set: false} // NULL
	l := NewLoader(store, newFakeObjectStore(), testLoaderCipher(t))
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.ToolGroups) != 2 {
		t.Fatalf("tool groups = %d, want 2 (all)", len(caps.ToolGroups))
	}
}

// Scenario: tool_groups = [] → 加载 0 个组。
func TestLoadCapabilities_ToolGroupsEmpty_LoadsNone(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)
	RegisterGroup("web", ToolGroup{Name: "web"})

	store := &fakeLoaderStore{toolGroups: []string{}, set: true}
	l := NewLoader(store, newFakeObjectStore(), testLoaderCipher(t))
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.ToolGroups) != 0 {
		t.Fatalf("tool groups = %d, want 0", len(caps.ToolGroups))
	}
}

// Scenario: tool_groups = ["web"] → 仅加载 web。
func TestLoadCapabilities_ToolGroupsSubset(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)
	RegisterGroup("web", ToolGroup{Name: "web"})
	RegisterGroup("file", ToolGroup{Name: "file"})

	store := &fakeLoaderStore{toolGroups: []string{"web"}, set: true}
	l := NewLoader(store, newFakeObjectStore(), testLoaderCipher(t))
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.ToolGroups) != 1 || caps.ToolGroups[0].Name != "web" {
		t.Fatalf("tool groups = %+v, want [web]", caps.ToolGroups)
	}
}

// Scenario: 并行拉取 SKILL.md — 单条失败 skip，其他不受影响。
func TestLoadCapabilities_SkillFetchFailureSkipsOne(t *testing.T) {
	os := newFakeObjectStore()
	os.data["skl-1/SKILL.md"] = []byte("content-1")
	os.data["skl-2/SKILL.md"] = []byte("content-2")
	os.fail["skl-bad/SKILL.md"] = errors.New("object store down")

	store := &fakeLoaderStore{
		set: true, toolGroups: []string{},
		skills: []SkillRow{
			{SkillID: "skl-1", StorageURL: storageURLForKey("skl-1/SKILL.md")},
			{SkillID: "skl-bad", StorageURL: storageURLForKey("skl-bad/SKILL.md")},
			{SkillID: "skl-2", StorageURL: storageURLForKey("skl-2/SKILL.md")},
		},
	}
	l := NewLoader(store, os, testLoaderCipher(t))
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.Skills) != 2 {
		t.Fatalf("skills = %d, want 2 (bad skipped)", len(caps.Skills))
	}
	ids := map[string]bool{}
	for _, s := range caps.Skills {
		ids[s.SkillID] = true
	}
	if !ids["skl-1"] || !ids["skl-2"] || ids["skl-bad"] {
		t.Fatalf("loaded skill ids = %v, want skl-1+skl-2 (no skl-bad)", ids)
	}
}

// Scenario: MCP headers 解密 — 加密字段变明文。
func TestLoadCapabilities_MCPHeaderDecrypt(t *testing.T) {
	cipher := testLoaderCipher(t)
	ct, _ := cipher.EncryptString("secret-token")
	store := &fakeLoaderStore{
		set: true, toolGroups: []string{},
		mcps: []MCPServerRow{{
			McpServerID: "mcp-1", TransportType: TransportSSE,
			Headers: map[string]any{
				"Authorization": map[string]any{EncryptedMarker: true, "value": ct},
				"Content-Type":  "application/json",
			},
		}},
	}
	l := NewLoader(store, newFakeObjectStore(), cipher)
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	if len(caps.MCPServers) != 1 {
		t.Fatalf("mcps = %d, want 1", len(caps.MCPServers))
	}
	auth := caps.MCPServers[0].Headers["Authorization"]
	if auth != "secret-token" {
		t.Fatalf("Authorization = %v, want decrypted secret-token", auth)
	}
	if caps.MCPServers[0].Headers["Content-Type"] != "application/json" {
		t.Fatal("plaintext header should pass through")
	}
}

// Scenario: override_config 合并 — override 值优先。
func TestLoadCapabilities_OverrideMerge(t *testing.T) {
	store := &fakeLoaderStore{
		set: true, toolGroups: []string{},
		mcps: []MCPServerRow{{
			McpServerID: "mcp-1", TransportType: TransportStdio,
			Env:     map[string]any{"BASE": "v1", "SHARED": "from-base"},
			Headers: map[string]any{"H": "base"},
			OverrideConfig: map[string]any{
				"env":     map[string]any{"SHARED": "from-override", "EXTRA": "x"},
				"headers": map[string]any{"H": "over"},
			},
		}},
	}
	l := NewLoader(store, newFakeObjectStore(), testLoaderCipher(t))
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("LoadCapabilities: %v", err)
	}
	env := caps.MCPServers[0].Env
	if env["SHARED"] != "from-override" {
		t.Fatalf("SHARED = %v, want from-override", env["SHARED"])
	}
	if env["BASE"] != "v1" {
		t.Fatalf("BASE = %v, want v1 (kept from base)", env["BASE"])
	}
	if env["EXTRA"] != "x" {
		t.Fatalf("EXTRA = %v, want x (added by override)", env["EXTRA"])
	}
	if caps.MCPServers[0].Headers["H"] != "over" {
		t.Fatalf("H = %v, want over (override wins)", caps.MCPServers[0].Headers["H"])
	}
}

// Scenario: 缓存命中 — TTL 内第二次不重新加载（通过修改 store 数据验证）。
func TestLoadCapabilities_CacheHit(t *testing.T) {
	os := newFakeObjectStore()
	os.data["skl-1/SKILL.md"] = []byte("v1")
	store := &fakeLoaderStore{
		set: true, toolGroups: []string{},
		skills: []SkillRow{{SkillID: "skl-1", StorageURL: storageURLForKey("skl-1/SKILL.md")}},
	}
	l := NewLoader(store, os, testLoaderCipher(t))
	caps1, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	// Mutate underlying data; a cache hit returns the stale (cached) value.
	os.data["skl-1/SKILL.md"] = []byte("v2")
	caps2, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if caps1.Skills[0].Content != "v1" || caps2.Skills[0].Content != "v1" {
		t.Fatalf("cache hit failed: caps1=%q caps2=%q, want v1 both", caps1.Skills[0].Content, caps2.Skills[0].Content)
	}
}

// Scenario: Invalidate → 下一次重新加载。
func TestLoadCapabilities_Invalidate(t *testing.T) {
	os := newFakeObjectStore()
	os.data["skl-1/SKILL.md"] = []byte("v1")
	store := &fakeLoaderStore{
		set: true, toolGroups: []string{},
		skills: []SkillRow{{SkillID: "skl-1", StorageURL: storageURLForKey("skl-1/SKILL.md")}},
	}
	l := NewLoader(store, os, testLoaderCipher(t))
	if _, err := l.LoadCapabilities(context.Background(), "agent-1"); err != nil {
		t.Fatal(err)
	}
	os.data["skl-1/SKILL.md"] = []byte("v2")
	l.Invalidate("agent-1")
	caps, err := l.LoadCapabilities(context.Background(), "agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if caps.Skills[0].Content != "v2" {
		t.Fatalf("after invalidate, content = %q, want v2", caps.Skills[0].Content)
	}
}

// Scenario: resolveToolGroups — 未注册组名 skip（不报错）。
func TestResolveToolGroups_UnknownSkipped(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)
	RegisterGroup("web", ToolGroup{Name: "web"})
	got := resolveToolGroups([]string{"web", "unknown"}, true, slog.Default())
	if len(got) != 1 || got[0].Name != "web" {
		t.Fatalf("got = %+v, want [web] (unknown skipped)", got)
	}
}
