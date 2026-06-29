package file

import (
	"errors"
	"path/filepath"
	"strings"
)

// Sandbox errors. These are tool-invocation errors (returned to the Agent), not
// HTTP handler errors.
var (
	// ErrAbsolutePathDenied is returned when the path is absolute (e.g.
	// "/etc/passwd"). Only sandbox-relative paths are allowed.
	ErrAbsolutePathDenied = errors.New("absolute_path_denied: absolute paths are not allowed")
	// ErrPathEscapeDenied is returned when the cleaned path escapes the sandbox
	// root (e.g. "../../etc/passwd").
	ErrPathEscapeDenied = errors.New("path_escape_denied: path escapes sandbox")
)

// maxFileBytes caps a read_file response at 1MB. Files larger than this are
// truncated and flagged.
const maxFileBytes = 1 << 20 // 1MB

// resolveSandboxPath returns the absolute path of rel inside root, or an error
// if rel is absolute or escapes root. filepath.Clean normalizes "..", but the
// prefix check is the real guard: even a clean path like "../x" would resolve
// outside root, so we verify the cleaned full path still starts with root + sep.
func resolveSandboxPath(root, rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", ErrAbsolutePathDenied
	}
	// Use Join (which Clean-s) for both halves, then verify containment. Joining
	// an escaped rel still produces a path outside root; the HasPrefix check
	// catches it.
	cleanRoot := filepath.Clean(root)
	full := filepath.Join(cleanRoot, rel)
	if !isWithin(cleanRoot, full) {
		return "", ErrPathEscapeDenied
	}
	return full, nil
}

// isWithin reports whether full is cleanRoot itself or a path beneath it. The
// separator guard prevents a sibling directory whose name is a prefix of root
// (e.g. root="/sandbox/a" vs full="/sandbox/ab") from matching.
func isWithin(cleanRoot, full string) bool {
	if full == cleanRoot {
		return true
	}
	prefix := cleanRoot + string(filepath.Separator)
	return strings.HasPrefix(full, prefix)
}
