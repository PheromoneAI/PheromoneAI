package file

import (
	"context"
	"fmt"
	"os"
)

type readTool struct {
	root string
}

func (t *readTool) Name() string { return "read_file" }
func (t *readTool) Description() string {
	return "Read a file from the sandbox. Args: path (string, sandbox-relative)."
}

// Invoke runs read_file. The path is confined to the sandbox; the result is
// truncated to maxFileBytes with a truncated flag.
func (t *readTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	rel, _ := args["path"].(string)
	full, err := resolveSandboxPath(t.root, rel)
	if err != nil {
		return nil, err
	}
	// full is confined to the sandbox by resolveSandboxPath (absolute/escape
	// paths are rejected), so the variable path is safe here.
	data, err := os.ReadFile(full) //nolint:gosec // G304: path is sandbox-validated above
	if err != nil {
		return nil, fmt.Errorf("read_file: %w", err)
	}
	truncated := len(data) > maxFileBytes
	if truncated {
		data = data[:maxFileBytes]
	}
	return map[string]any{
		"path":       rel,
		"content":    string(data),
		"truncated":  truncated,
		"size_bytes": len(data),
	}, nil
}
