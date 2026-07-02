//go:build integration

package pg_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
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
		StorageSize: int64Ptr(42), Enabled: true, Status: plugin.StatusPublished,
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

	list, err := store.ListSkills(ctx, plugin.ScopePublished, "")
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
		Enabled:   true, Status: plugin.StatusPublished,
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
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-a", Name: "a", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/a", Enabled: true, Status: plugin.StatusPublished})
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-b", Name: "b", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/b", Enabled: true, Status: plugin.StatusPublished})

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
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "skl-c", Name: "c", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://skills/c", Enabled: true, Status: plugin.StatusPublished})
	store.ReplaceAgentSkills(ctx, "agent_1", []string{"skl-c"})

	n, err := store.CountAgentSkills(ctx, "skl-c")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

// Scenario: ListSkills scope 过滤 — published/mine/all 返回不同集合。
func TestPluginStore_ListSkillsScope(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()

	// seed a second user so "mine" is selective.
	if _, err := c.Pool.Exec(ctx, `INSERT INTO users (user_id) VALUES ('u_alice') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("seed alice: %v", err)
	}
	alice := "u_alice"
	// published+enabled (alice) — visible everywhere.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_pub", Name: "pub", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p", Enabled: true, Status: plugin.StatusPublished, CreatedBy: &alice})
	// pending (alice) — only mine + admin.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_pen", Name: "pen", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p2", Enabled: true, Status: plugin.StatusPending, CreatedBy: &alice})
	// rejected (alice) — only mine + admin.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_rej", Name: "rej", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p3", Enabled: true, Status: plugin.StatusRejected, CreatedBy: &alice})
	// published but disabled (alice) — not in published scope, but in mine + admin.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_dis", Name: "dis", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p4", Enabled: false, Status: plugin.StatusPublished, CreatedBy: &alice})

	// ScopePublished: only sk_pub.
	pub, err := store.ListSkills(ctx, plugin.ScopePublished, "")
	if err != nil {
		t.Fatalf("ListSkills published: %v", err)
	}
	if len(pub) != 1 || pub[0].SkillID != "sk_pub" {
		t.Fatalf("published scope = %+v", pub)
	}

	// ScopeMine (alice): all 4.
	mine, err := store.ListSkills(ctx, plugin.ScopeMine, "u_alice")
	if err != nil {
		t.Fatalf("ListSkills mine: %v", err)
	}
	if len(mine) != 4 {
		t.Fatalf("mine scope len = %d, want 4: %+v", len(mine), mine)
	}

	// ScopeAll: all 4.
	all, err := store.ListSkills(ctx, plugin.ScopeAll, "")
	if err != nil {
		t.Fatalf("ListSkills all: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("all scope len = %d, want 4", len(all))
	}
}

// Scenario: ReviewSkill 审核流转 — pending→published / pending→rejected。
func TestPluginStore_ReviewSkill(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()
	alice := "u_alice"
	if _, err := c.Pool.Exec(ctx, `INSERT INTO users (user_id) VALUES ('u_admin'),('u_alice') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk1", Name: "s1", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://1", Enabled: true, Status: plugin.StatusPending, CreatedBy: &alice})

	// Approve.
	pub, err := store.ReviewSkill(ctx, "sk1", "u_admin", "approve", "")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if pub.Status != plugin.StatusPublished || pub.ReviewedBy == nil || *pub.ReviewedBy != "u_admin" || pub.ReviewedAt == nil {
		t.Fatalf("after approve = %+v", pub)
	}

	// Reject a different pending skill.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk2", Name: "s2", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://2", Enabled: true, Status: plugin.StatusPending, CreatedBy: &alice})
	rej, err := store.ReviewSkill(ctx, "sk2", "u_admin", "reject", "dangerous calls")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rej.Status != plugin.StatusRejected || rej.RejectReason == nil || *rej.RejectReason != "dangerous calls" {
		t.Fatalf("after reject = %+v", rej)
	}

	// Not-found on review.
	if _, err := store.ReviewSkill(ctx, "nope", "u_admin", "approve", ""); !errors.Is(err, plugin.ErrSkillNotFound) {
		t.Fatalf("err = %v, want ErrSkillNotFound", err)
	}
}

// Scenario: SetSkillVisibility 下架/上架 — enabled 切换。
func TestPluginStore_SetSkillVisibility(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk1", Name: "s1", SkillSource: plugin.SkillSourceBuiltin, StorageURL: "s3://1", Enabled: true, Status: plugin.StatusPublished})

	off, err := store.SetSkillVisibility(ctx, "sk1", false)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if off.Enabled {
		t.Fatalf("after disable = %+v", off)
	}
	// disabled + published is NOT in ScopePublished.
	pub, _ := store.ListSkills(ctx, plugin.ScopePublished, "")
	if len(pub) != 0 {
		t.Fatalf("disabled skill still in published scope: %+v", pub)
	}

	on, err := store.SetSkillVisibility(ctx, "sk1", true)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !on.Enabled {
		t.Fatalf("after enable = %+v", on)
	}
}

// Scenario: ListEnabledSkillsForAgent 只返 published+enabled — pending/rejected 被过滤。
func TestPluginStore_LoadFiltersUnpublished(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamAndAgent(t, c)
	store := pg.NewPluginStore(c.Pool)
	ctx := context.Background()
	alice := "u_alice"
	if _, err := c.Pool.Exec(ctx, `INSERT INTO users (user_id) VALUES ('u_alice') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("seed alice: %v", err)
	}
	// published+enabled → loaded.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_pub", Name: "pub", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p", Enabled: true, Status: plugin.StatusPublished, CreatedBy: &alice})
	// pending → NOT loaded even if linked.
	store.CreateSkill(ctx, plugin.CreateSkillParams{SkillID: "sk_pen", Name: "pen", SkillSource: plugin.SkillSourceOrganization, StorageURL: "s3://p2", Enabled: true, Status: plugin.StatusPending, CreatedBy: &alice})
	store.ReplaceAgentSkills(ctx, "agent_1", []string{"sk_pub", "sk_pen"})

	loaded, err := store.ListEnabledSkillsForAgent(ctx, "agent_1")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded) != 1 || loaded[0].SkillID != "sk_pub" {
		t.Fatalf("loaded = %+v, want only sk_pub", loaded)
	}
}
