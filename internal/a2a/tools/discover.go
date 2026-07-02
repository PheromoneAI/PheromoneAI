// Package tools implements the two A2A tools the Worker injects into every
// Agent's tool list: discover_agents (catalog search) and a2a_call (invoke
// another agent, sync or async). Both implement the pheromoneai plugin.Tool
// interface (Name/Description/Invoke); the Worker wraps them via
// plugin.NewEinoTool so eino's ReAct loop can call them.
//
// The tools read the A2A caller identity (agent_id + team_id) + the per-run
// Service Token from the context the Worker injects in Runner.Execute
// (a2a.WithCaller / a2a.WithServiceToken). They are NOT part of any ToolGroup
// — the Worker always injects them, regardless of Agent.tool_groups.
package tools

import (
	"context"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// discoverTool implements plugin.Tool for discover_agents.
type discoverTool struct {
	store   a2a.DiscoverStore
	metrics a2a.Metrics
}

// NewDiscoverTool builds the discover_agents tool. The store backs the
// visibility-filtered catalog query; metrics records a2a_discover_calls_total.
func NewDiscoverTool(store a2a.DiscoverStore, metrics a2a.Metrics) plugin.Tool {
	if metrics == nil {
		metrics = a2a.NoopMetrics()
	}
	return &discoverTool{store: store, metrics: metrics}
}

// Name is the eino tool invocation identifier.
func (t *discoverTool) Name() string { return "discover_agents" }

// Description is the LLM-facing summary.
func (t *discoverTool) Description() string {
	return "Discover other agents available for A2A collaboration. " +
		"Returns each agent's id, name, and Agent Card (skills, capabilities). " +
		"Optional filters: skill (exact skill name), keyword (matches name or description), " +
		"input_mode, output_mode. Only agents visible to the caller (same team or public) " +
		"are returned; the caller itself is excluded. Use this before a2a_call to find the " +
		"right agent for a sub-task."
}

// Invoke runs the discover query. args may carry skill / keyword / input_mode /
// output_mode (all optional). The caller identity comes from the context the
// Worker injected (a2a.WithCaller).
func (t *discoverTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	caller := a2a.CallerFromContext(ctx)
	filter := a2a.DiscoverFilter{
		CallerAgentID: caller.AgentID,
		CallerTeamID:  caller.TeamID,
		Skill:         stringArg(args, "skill"),
		Keyword:       stringArg(args, "keyword"),
	}
	// input_mode / output_mode are accepted but v0.1 ignores them (the catalog
	// query does not filter on modes; every card advertises the default modes).
	agents, err := t.store.DiscoverAgents(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("discover_agents: %w", err)
	}
	t.metrics.DiscoverCalls(caller.AgentID)
	return agents, nil
}

// stringArg reads a string-typed argument from the args map (empty when absent
// or non-string).
func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}
