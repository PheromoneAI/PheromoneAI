//go:build integration

package pg_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/internal/plugin"
	"github.com/agentmesh/agentmesh/internal/store/pg"
)

func pluginTestCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

// seedTeamAndAgent inserts a team + creator + agent so the plugin tables' FKs
// (agent_skills.agent_id, mcp via agent_mcp_servers) have valid targets.
func seedTeamAndAgent(t *testing.T, c *pg.Client) {
	t.Helper()
	ctx := context.Background()
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','Team1','u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES ('agent_1','writer','t1','u_owner') ON CONFLICT DO NOTHING;
	`)
	if err != nil {
		t.Fatalf("seed team/agent: %v", err)
	}
}

func strPtr(v string) *string { return &v }
func int64Ptr(v int64) *int64 { return &v }

// Scenario: Skill CRUD 往返 — create → get → list → update → delete。
func TestPluginStore_SkillCRUDD(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()

	row, err := store.CreateSkill(ctx, plugin.CreateSkillParams{
		SkillID: "skl-1", Name: "writer", Version: "1.0.0",
		SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/skl-1/SKILL.md",
		StorageSize: int64Ptr(42), Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateSkill: %v", err)
	}
	if row.Name != "writer" {
		t.Fatalf("row = %+v", row)
	}

	got, err := store.GetSkill(ctx, "skl-1")
	if err != nil {
		t.Fatalf("GetSkill: %v", err)
	}
	if got.StorageURL != "s3://skills/skl-1/SKILL.md" {
		t.Fatalf("storage_url = %s", got.StorageURL)
	}

	list, err := store.ListSkills(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSkills len = %d err=%v", len(list), err)
	}

	desc := "updated desc"
	enabled := false
	updated, err := store.UpdateSkill(ctx, "skl-1", plugin.UpdateSkillParams{Description: &desc, Enabled: &enabled})
	if err != nil {
		t.Fatalf("UpdateSkill: %v", err)
	}
	if updated.Description != "updated desc" || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}

	// not-found
	if _, err := store.GetSkill(ctx, "nope"); !errors.Is(err, plugin.ErrSkillNotFound) {
		t.Fatalf("err = %v, want ErrSkillNotFound", err)
	}

	if err := store.DeleteSkill(ctx, "skl-1"); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
}

// Scenario: MCP CRUD + headers JSONB 往返。
func TestPluginStore_MCPCRUD(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()

	row, err := store.CreateMCPServer(ctx, plugin.CreateMCPServerParams{
		McpServerID: "mcp-1", Name: "weather", TransportType: plugin.TransportSSE,
		ServerURL: strPtr("https://mcp.example.com/sse"),
		Args:      []any{"--port", "8080"},
		Env:       map[string]any{"FOO": "bar"},
		Headers:   map[string]any{"Authorization": map[string]any{"_encrypted": true, "value": "ct"}, "Content-Type": "application/json"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	if row.TransportType != plugin.TransportSSE {
		t.Fatalf("transport = %s", row.TransportType)
	}
	// JSONB round-trips as decoded maps.
	if row.Env["FOO"] != "bar" {
		t.Fatalf("env = %v", row.Env)
	}
	auth := row.Headers["Authorization"].(map[string]any)
	if auth["_encrypted"] != true {
		t.Fatal("encrypted marker lost")
	}

	got, err := store.GetMCPServer(ctx, "mcp-1")
	if err != nil {
		t.Fatalf("GetMCPServer: %v", err)
	}
	if got.Args[0] != "--port" {
		t.Fatalf("args = %v", got.Args)
	}

	if err := store.DeleteMCPServer(ctx, "mcp-1"); err != nil {
		t.Fatalf("DeleteMCPServer: %v", err)
	}
}

// Scenario: ReplaceAgentSkills 事务 — DELETE + INSERT 全量替换。
func TestPluginStore_ReplaceAgentSkills(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-a", Name: "a", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/a", Enabled: true})
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-b", Name: "b", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/b", Enabled: true})

	if err := store.ReplaceAgentSkills(ctx, "agent_1", []string{"skl-a"}); err != nil {
		t.Fatalf("replace 1: %v", err)
	}
	skills, err := store.ListEnabledSkillsForAgent(ctx, "agent_1")
	if err != nil || len(skills) != 1 || skills[0].SkillID != "skl-a" {
		t.Fatalf("after replace 1: %v", skills)
	}

	// Full replace swaps to skl-b; skl-a link is gone.
	if err := store.ReplaceAgentSkills(ctx, "agent_1", []string{"skl-b"}); err != nil {
		t.Fatalf("replace 2: %v", err)
	}
	skills, _ = store.ListEnabledSkillsForAgent(ctx, "agent_1")
	if len(skills) != 1 || skills[0].SkillID != "skl-b" {
		t.Fatalf("after replace 2: %v", skills)
	}

	// Empty set clears all links.
	if err := store.ReplaceAgentSkills(ctx, "agent_1", []string{}); err != nil {
		t.Fatalf("replace 3: %v", err)
	}
	skills, _ = store.ListEnabledSkillsForAgent(ctx, "agent_1")
	if len(skills) != 0 {
		t.Fatalf("after replace 3: %v", skills)
	}
}

// Scenario: tool_groups 三态 — NULL/[]/[...]。
func TestPluginStore_ToolGroupsThreeStates(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()

	// Default (0004) is '[]' → set=true, empty.
	groups, set, err := store.GetAgentToolGroups(ctx, "agent_1")
	if err != nil {
		t.Fatalf("get default: %v", err)
	}
	if !set || len(groups) != 0 {
		t.Fatalf("default groups = %v set=%v, want set=true empty", groups, set)
	}

	// Write NULL (set=false) → all-groups semantics.
	if err := store.UpdateAgentToolGroups(ctx, "agent_1", nil, false); err != nil {
		t.Fatalf("set null: %v", err)
	}
	groups, set, _ = store.GetAgentToolGroups(ctx, "agent_1")
	if set {
		t.Fatalf("after null: set=%v groups=%v, want set=false (NULL)", set, groups)
	}

	// Write subset ["web"].
	if err := store.UpdateAgentToolGroups(ctx, "agent_1", []string{"web", "file"}, true); err != nil {
		t.Fatalf("set subset: %v", err)
	}
	groups, set, _ = store.GetAgentToolGroups(ctx, "agent_1")
	if !set || len(groups) != 2 || groups[0] != "web" {
		t.Fatalf("after subset: groups=%v set=%v", groups, set)
	}
	// Verify the raw column carries the JSON array.
	var raw []byte
	c.Pool.QueryRow(ctx, "SELECT tool_groups FROM agents WHERE agent_id='agent_1'").Scan(&raw)
	var check []string
	json.Unmarshal(raw, &check)
	if len(check) != 2 {
		t.Fatalf("raw tool_groups = %s", raw)
	}
}

// Scenario: CountAgentSkills — 有引用时计数>0。
func TestPluginStore_CountAgentSkills(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-c", Name: "c", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/c", Enabled: true})
	store.ReplaceAgentSkills(ctx, "agent_1", []string{"skl-c"})

	n, err := store.CountAgentSkills(ctx, "skl-c")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}
