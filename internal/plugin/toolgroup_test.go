package plugin

import (
	"context"
	"testing"
)

// stubTool is a minimal Tool for registry tests (avoids importing the web/file
// sub-packages, which would create a test-only import cycle plugin→web→plugin).
type stubTool struct{ name string }

func (s *stubTool) Name() string                                        { return s.name }
func (s *stubTool) Description() string                                 { return "stub" }
func (s *stubTool) Invoke(context.Context, map[string]any) (any, error) { return nil, nil }

// Scenario: 注册 → 取出 → 列表。
func TestRegisterGroupAndGet(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)

	RegisterGroup("web", ToolGroup{Name: "web", Tools: []Tool{&stubTool{"web_search"}}})
	RegisterGroup("file", ToolGroup{Name: "file", Tools: []Tool{&stubTool{"read_file"}}})

	g, ok := GetGroup("web")
	if !ok {
		t.Fatal("GetGroup(web) not found")
	}
	if g.Name != "web" || len(g.Tools) != 1 {
		t.Fatalf("group = %+v, want name=web with 1 tool", g)
	}
	if _, ok := GetGroup("nonexistent"); ok {
		t.Fatal("GetGroup(nonexistent) should be false")
	}
	names := GroupNames()
	if len(names) != 2 {
		t.Fatalf("GroupNames len = %d, want 2", len(names))
	}
}

// Scenario: 重名注册 panic，信息 "duplicate tool group: <name>"。
func TestRegisterGroup_DuplicatePanics(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)

	RegisterGroup("web", ToolGroup{Name: "web"})
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic on duplicate registration, got none")
		}
		msg, _ := r.(string)
		if msg != "duplicate tool group: web" {
			t.Fatalf("panic msg = %q, want %q", msg, "duplicate tool group: web")
		}
	}()
	RegisterGroup("web", ToolGroup{Name: "web"})
}

// Scenario: 空名注册 panic。
func TestRegisterGroup_EmptyNamePanics(t *testing.T) {
	resetGroupsForTest()
	t.Cleanup(resetGroupsForTest)

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on empty name, got none")
		}
	}()
	RegisterGroup("", ToolGroup{Name: "x"})
}
