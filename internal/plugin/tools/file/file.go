// Package file is the built-in "file" ToolGroup: read_file + write_file, both
// sandboxed to sandboxRoot/{run_id}/.
//
// v0.1 ships stub tools satisfying plugin.Tool (no eino dependency). The
// sandbox path-escape check is real and unit-tested — it is the
// security-critical logic. The tools read/write bytes directly; a richer
// filesystem abstraction lands with the eino runner (add-worker-with-eino).
package file

import "github.com/PheromoneAI/pheromoneai/internal/plugin"

// Group builds the "file" ToolGroup rooted at sandboxRoot. Each run gets its
// own subdirectory under sandboxRoot (the runner passes sandboxRoot/{run_id});
// the tools confine every path to that directory.
func Group(sandboxRoot string) plugin.ToolGroup {
	return plugin.ToolGroup{
		Name:        "file",
		Description: "Sandboxed file tools: read_file and write_file",
		Tools: []plugin.Tool{
			&readTool{root: sandboxRoot},
			&writeTool{root: sandboxRoot},
		},
	}
}
