// Package plugin hosts the Skill/MCP/ToolGroup registry and the worker-side
// capability loader. It is the consumer of the ObjectStore (internal/storage)
// and the crypto Cipher (MCP header encryption), and is implemented against
// Postgres by internal/store/pg.PluginStore.
//
// Layout:
//   - toolgroup.go        ToolGroup registry (RegisterGroup/GetGroup/ListGroups)
//   - builtin.go          RegisterAllBuiltinGroups (web + file)
//   - tools/web, tools/file  the two built-in ToolGroups (stub tools; eino
//     lands in add-worker-with-eino and adapts these)
//   - store.go            Store interface + DTOs + error sentinels
//   - dto.go              request/response DTOs + validation constants
//   - skill_validator.go  SKILL.md frontmatter/size/UTF-8 validation
//   - loader.go           LoadCapabilities (worker) + LRU cache
//   - invalidation_subscriber.go  Redis Pub/Sub -> loader.Invalidate
//   - handler/            admin HTTP handlers (Skill/MCP CRUD + agent capability links)
package plugin

import (
	"context"
	"fmt"
	"sync"
)

// Tool is the pheromoneai-internal tool contract. v0.1 ships stub tools that
// satisfy this interface without depending on eino (eino is added by
// add-worker-with-eino, which wraps these via an adapter). Invoke receives the
// tool's arguments as a decoded map; the return is an arbitrary JSON-encodable
// value.
type Tool interface {
	// Name is the tool's invocation identifier (e.g. "web_search").
	Name() string
	// Description is the human/LLM-facing summary.
	Description() string
	// Invoke runs the tool. args carries the decoded arguments.
	Invoke(ctx context.Context, args map[string]any) (any, error)
}

// ToolGroup is a named bundle of tools registered at process start. An Agent's
// tool_groups field references group names; LoadCapabilities resolves names to
// the registered groups.
type ToolGroup struct {
	Name        string
	Description string
	Tools       []Tool
}

var (
	groupsMu sync.RWMutex
	groups   = map[string]ToolGroup{}
)

// RegisterGroup registers a ToolGroup under name. A duplicate name is a
// programming error (two builtins colliding), so it panics rather than silently
// overwriting — the crash surfaces the bug at startup instead of at runtime.
func RegisterGroup(name string, g ToolGroup) {
	if name == "" {
		panic("plugin: empty tool group name")
	}
	groupsMu.Lock()
	defer groupsMu.Unlock()
	if _, exists := groups[name]; exists {
		panic(fmt.Sprintf("duplicate tool group: %s", name))
	}
	groups[name] = g
}

// GetGroup returns the registered group by name and whether it exists.
func GetGroup(name string) (ToolGroup, bool) {
	groupsMu.RLock()
	defer groupsMu.RUnlock()
	g, ok := groups[name]
	return g, ok
}

// ListGroups returns every registered group. The order is not guaranteed to
// match registration order; callers must not rely on it (see the
// "RegisterAllBuiltinGroups" spec scenario).
func ListGroups() []ToolGroup {
	groupsMu.RLock()
	defer groupsMu.RUnlock()
	out := make([]ToolGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	return out
}

// GroupNames returns the registered group names, for tool_groups validation.
func GroupNames() []string {
	groupsMu.RLock()
	defer groupsMu.RUnlock()
	out := make([]string, 0, len(groups))
	for name := range groups {
		out = append(out, name)
	}
	return out
}

// resetGroupsForTest clears the registry. Tests only.
func resetGroupsForTest() {
	groupsMu.Lock()
	defer groupsMu.Unlock()
	groups = map[string]ToolGroup{}
}
