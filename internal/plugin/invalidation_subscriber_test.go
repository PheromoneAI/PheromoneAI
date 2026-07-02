//go:build integration

package plugin_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// memObjectStore is a tiny in-memory ObjectStore for the subscriber test (no
// MinIO needed — this test only exercises Pub/Sub → Invalidate).
type memObjectStore struct{ data map[string][]byte }

func (s *memObjectStore) Put(_ context.Context, _, key string, data []byte, _ string) (string, error) {
	s.data[key] = data
	return "s3://b/" + key, nil
}
func (s *memObjectStore) Get(_ context.Context, u string) ([]byte, error) {
	// u is "s3://b/{key}"; strip the prefix to find the stored key.
	key := strings.TrimPrefix(u, "s3://b/")
	return s.data[key], nil
}
func (s *memObjectStore) Delete(_ context.Context, _ string) error { return nil }

// Scenario: Redis PUBLISH agent:{id}:invalidate → subscriber calls
// loader.Invalidate(id) → next LoadCapabilities re-reads (cache miss).
func TestInvalidationSubscriber_PubSubInvalidates(t *testing.T) {
	ctx := context.Background()
	rh := dbtest.NewRedis(ctx, t)

	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	if err != nil {
		t.Fatalf("open redis: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	cipher, _ := crypto.NewCipher(make([]byte, 32))
	store := &countingStore{}
	os := &memObjectStore{data: map[string][]byte{}}
	os.data["skl-1/SKILL.md"] = []byte("v1")
	loader := plugin.NewLoader(store, os, cipher)

	sub := plugin.NewInvalidationSubscriber(loader, rdb, nil)
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = sub.Run(subCtx) }()

	// Give the PSubscribe time to register with Redis before publishing
	// (SUBSCRIBE is async; the ACK lags the call). The 60s cache TTL is the
	// fallback if a message is published before the subscription lands.
	time.Sleep(500 * time.Millisecond)

	// First load populates the cache with v1.
	caps, err := loader.LoadCapabilities(ctx, "agent-9")
	if err != nil {
		t.Fatalf("load 1: %v", err)
	}
	if caps.Skills[0].Content != "v1" {
		t.Fatalf("load 1 content = %q", caps.Skills[0].Content)
	}

	// Mutate the underlying object; the cache would still return v1 until the
	// subscriber invalidates the entry.
	os.data["skl-1/SKILL.md"] = []byte("v2")

	// Publish the invalidation. The subscriber should drop the cache entry.
	if err := rdb.Publish(ctx, "agent:agent-9:invalidate", "").Err(); err != nil {
		t.Fatalf("publish: %v", err)
	}

	// Wait for the subscriber to process (poll the load result for v2).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		caps, err := loader.LoadCapabilities(ctx, "agent-9")
		if err == nil && caps.Skills[0].Content == "v2" {
			return // success: cache was invalidated, fresh load returned v2
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("cache was not invalidated within 3s after publish")
}

// countingStore is a minimal plugin.Store returning one skill for agent-9.
type countingStore struct{}

func (s *countingStore) GetAgentToolGroups(context.Context, string) ([]string, bool, error) {
	return nil, false, nil // NULL → all groups
}
func (s *countingStore) ListEnabledSkillsForAgent(_ context.Context, _ string) ([]plugin.SkillRow, error) {
	return []plugin.SkillRow{{SkillID: "skl-1", StorageURL: "s3://b/skl-1/SKILL.md"}}, nil
}
func (s *countingStore) ListEnabledMCPServersForAgent(context.Context, string) ([]plugin.MCPServerRow, error) {
	return nil, nil
}
func (s *countingStore) CreateSkill(context.Context, plugin.CreateSkillParams) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, nil
}
func (s *countingStore) GetSkill(context.Context, string) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, plugin.ErrSkillNotFound
}
func (s *countingStore) GetSkillByName(context.Context, string) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, plugin.ErrSkillNotFound
}
func (s *countingStore) ListSkills(context.Context, plugin.ListScope, string) ([]plugin.SkillRow, error) { return nil, nil }
func (s *countingStore) UpdateSkill(context.Context, string, plugin.UpdateSkillParams) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, nil
}
func (s *countingStore) DeleteSkill(context.Context, string) error               { return nil }
func (s *countingStore) CountAgentSkills(context.Context, string) (int64, error) { return 0, nil }
func (s *countingStore) ListAgentsUsingSkill(context.Context, string) ([]plugin.AgentRef, error) {
	return nil, nil
}
func (s *countingStore) DeleteAgentSkills(context.Context, string) error { return nil }
func (s *countingStore) ReviewSkill(context.Context, string, string, string, string) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, nil
}
func (s *countingStore) SetSkillVisibility(context.Context, string, bool) (plugin.SkillRow, error) {
	return plugin.SkillRow{}, nil
}
func (s *countingStore) CreateMCPServer(context.Context, plugin.CreateMCPServerParams) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, nil
}
func (s *countingStore) GetMCPServer(context.Context, string) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
}
func (s *countingStore) GetMCPServerByName(context.Context, string) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, plugin.ErrMCPNotFound
}
func (s *countingStore) ListMCPServers(context.Context, plugin.ListScope, string) ([]plugin.MCPServerRow, error) {
	return nil, nil
}
func (s *countingStore) UpdateMCPServer(context.Context, string, plugin.UpdateMCPServerParams) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, nil
}
func (s *countingStore) DeleteMCPServer(context.Context, string) error               { return nil }
func (s *countingStore) CountAgentMCPServers(context.Context, string) (int64, error) { return 0, nil }
func (s *countingStore) ListAgentsUsingMCPServer(context.Context, string) ([]plugin.AgentRef, error) {
	return nil, nil
}
func (s *countingStore) DeleteAgentMCPServers(context.Context, string) error        { return nil }
func (s *countingStore) ReviewMCPServer(context.Context, string, string, string, string) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, nil
}
func (s *countingStore) SetMCPVisibility(context.Context, string, bool) (plugin.MCPServerRow, error) {
	return plugin.MCPServerRow{}, nil
}
func (s *countingStore) ReplaceAgentSkills(context.Context, string, []string) error { return nil }
func (s *countingStore) ReplaceAgentMCPServers(context.Context, string, []plugin.AgentMCPLink) error {
	return nil
}
func (s *countingStore) UpdateAgentToolGroups(context.Context, string, []string, bool) error {
	return nil
}
