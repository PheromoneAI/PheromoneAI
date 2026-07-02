// Package builtin registers pheromoneai's built-in ToolGroups. It lives in a
// sub-package (not package plugin) to avoid an import cycle: the web/file
// tool packages import plugin (for plugin.ToolGroup), so plugin cannot import
// them back. main calls RegisterAllBuiltinGroups explicitly at startup, before
// the HTTP server starts — mirroring the LLMProvider registration strategy in
// internal/model/providers.
package builtin

import (
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/plugin/tools/file"
	"github.com/PheromoneAI/pheromoneai/internal/plugin/tools/web"
)

// SandboxRoot is the default worker sandbox root. The eino runner
// (add-worker-with-eino) overrides it per-run with sandboxRoot/{run_id}; this
// default applies when groups are registered at process start before any run.
const SandboxRoot = "/var/lib/pheromoneai/sandbox"

// RegisterAllBuiltinGroups registers the v0.1 built-in ToolGroups: web and
// file. It MUST be called once at admin/worker startup, before any handler or
// loader that references ListGroups()/GroupNames(). A duplicate call panics
// (RegisterGroup rejects re-registration).
func RegisterAllBuiltinGroups() {
	plugin.RegisterGroup("web", web.Group(web.Config{}))
	plugin.RegisterGroup("file", file.Group(SandboxRoot))
}
