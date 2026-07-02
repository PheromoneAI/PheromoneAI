package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

type fakeDiscoverStore struct {
	agents []a2a.DiscoveredAgent
	got    a2a.DiscoverFilter
	err    error
}

func (f *fakeDiscoverStore) DiscoverAgents(_ context.Context, filter a2a.DiscoverFilter) ([]a2a.DiscoveredAgent, error) {
	f.got = filter
	if f.err != nil {
		return nil, f.err
	}
	return f.agents, nil
}

func newDiscoverTool(store a2a.DiscoverStore) plugin.Tool {
	return NewDiscoverTool(store, a2a.NoopMetrics())
}

func TestDiscoverTool_NameAndDescription(t *testing.T) {
	tool := newDiscoverTool(&fakeDiscoverStore{})
	if tool.Name() != "discover_agents" {
		t.Errorf("Name = %q, want discover_agents", tool.Name())
	}
	if tool.Description() == "" {
		t.Error("Description empty")
	}
}

func TestDiscoverTool_Invoke_PassesCallerFromContext(t *testing.T) {
	store := &fakeDiscoverStore{
		agents: []a2a.DiscoveredAgent{
			{AgentID: "agent-B", Name: "B", Label: "translator", Card: json.RawMessage(`{"name":"B"}`)},
		},
	}
	tool := newDiscoverTool(store)
	ctx := a2a.WithCaller(context.Background(), "agent-A", "team-1")

	out, err := tool.Invoke(ctx, map[string]any{
		"skill":   "translation",
		"keyword": "trans",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// The store received the caller + filters from context/args.
	if store.got.CallerAgentID != "agent-A" || store.got.CallerTeamID != "team-1" {
		t.Errorf("filter caller = %+v, want agent-A/team-1", store.got)
	}
	if store.got.Skill != "translation" || store.got.Keyword != "trans" {
		t.Errorf("filter = %+v", store.got)
	}
	// Result is a JSON array of the discovered agents.
	b, _ := json.Marshal(out)
	var arr []map[string]any
	if err := json.Unmarshal(b, &arr); err != nil {
		t.Fatalf("result not array: %v (%s)", err, b)
	}
	if len(arr) != 1 || arr[0]["agent_id"] != "agent-B" {
		t.Errorf("result = %s", b)
	}
}

func TestDiscoverTool_Invoke_NoCallerContext(t *testing.T) {
	// Without a caller in context (should not happen for the worker-injected
	// tool, but must not panic), the filter is zero-valued — the store applies
	// public-only visibility.
	store := &fakeDiscoverStore{agents: nil}
	tool := newDiscoverTool(store)
	_, err := tool.Invoke(context.Background(), map[string]any{})
	if err != nil {
		t.Fatalf("Invoke no-caller: %v", err)
	}
	if store.got.CallerAgentID != "" || store.got.CallerTeamID != "" {
		t.Errorf("filter = %+v, want zero caller", store.got)
	}
}

func TestDiscoverTool_Invoke_StoreError(t *testing.T) {
	// A store error surfaces as a tool error (the eino adapter wraps it into a
	// tool_result for the LLM; the run does not fail).
	store := &fakeDiscoverStore{err: errors.New("db down")}
	tool := newDiscoverTool(store)
	_, err := tool.Invoke(a2a.WithCaller(context.Background(), "a", "t"), map[string]any{})
	if err == nil {
		t.Fatal("Invoke store error: want error, got nil")
	}
}
