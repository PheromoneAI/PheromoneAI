package file

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

type writeTool struct {
	root string
}

func (t *writeTool) Name() string { return "write_file" }
func (t *writeTool) Description() string {
	return "Write a file in the sandbox. Args: path (string, sandbox-relative), content (string)."
}

// Invoke runs write_file. The path is confined to the sandbox; parent
// directories are created so the Agent can write to nested paths.
func (t *writeTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	rel, _ := args["path"].(string)
	content, _ := args["content"].(string)
	full, err := resolveSandboxPath(t.root, rel)
	if err != nil {
		return nil, err
	}
	// MkdirAll the parent so nested writes work; the parent is still inside the
	// sandbox (resolveSandboxPath already confined full). 0o750 satisfies gosec
	// G301 (<=0750) while keeping owner-rwx / group-r-x.
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return nil, fmt.Errorf("write_file mkdir: %w", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("write_file: %w", err)
	}
	return map[string]any{
		"path":       rel,
		"size_bytes": len(content),
	}, nil
}
