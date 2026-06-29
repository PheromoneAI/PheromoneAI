package file

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scenario: read_file/write_file 在沙盒内正常工作。
func TestReadWrite_RoundTrip(t *testing.T) {
	root := t.TempDir()
	rt := &readTool{root: root}
	wt := &writeTool{root: root}

	if _, err := wt.Invoke(context.Background(), map[string]any{"path": "notes.txt", "content": "hello sandbox"}); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := rt.Invoke(context.Background(), map[string]any{"path": "notes.txt"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	m := res.(map[string]any)
	if m["content"] != "hello sandbox" {
		t.Fatalf("content = %v", m["content"])
	}
	if m["truncated"] != false {
		t.Fatalf("truncated = %v, want false", m["truncated"])
	}
}

// Scenario: 绝对路径 → absolute_path_denied。
func TestRead_AbsolutePathDenied(t *testing.T) {
	rt := &readTool{root: t.TempDir()}
	_, err := rt.Invoke(context.Background(), map[string]any{"path": "/etc/passwd"})
	if !errors.Is(err, ErrAbsolutePathDenied) {
		t.Fatalf("err = %v, want ErrAbsolutePathDenied", err)
	}
}

// Scenario: 路径穿越 → path_escape_denied。
func TestRead_PathEscapeDenied(t *testing.T) {
	rt := &readTool{root: t.TempDir()}
	_, err := rt.Invoke(context.Background(), map[string]any{"path": "../../etc/passwd"})
	if !errors.Is(err, ErrPathEscapeDenied) {
		t.Fatalf("err = %v, want ErrPathEscapeDenied", err)
	}
}

// Scenario: 写入穿越路径 → path_escape_denied。
func TestWrite_PathEscapeDenied(t *testing.T) {
	wt := &writeTool{root: t.TempDir()}
	_, err := wt.Invoke(context.Background(), map[string]any{"path": "../escape.txt", "content": "x"})
	if !errors.Is(err, ErrPathEscapeDenied) {
		t.Fatalf("err = %v, want ErrPathEscapeDenied", err)
	}
}

// Scenario: 嵌套路径写入 → 父目录自动创建。
func TestWrite_NestedPath(t *testing.T) {
	root := t.TempDir()
	wt := &writeTool{root: root}
	rt := &readTool{root: root}
	if _, err := wt.Invoke(context.Background(), map[string]any{"path": "sub/dir/file.txt", "content": "nested"}); err != nil {
		t.Fatalf("write nested: %v", err)
	}
	// Verify the file landed inside the sandbox, not above it.
	full := filepath.Join(root, "sub/dir/file.txt")
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("nested file not created inside sandbox: %v", err)
	}
	res, _ := rt.Invoke(context.Background(), map[string]any{"path": "sub/dir/file.txt"})
	if res.(map[string]any)["content"] != "nested" {
		t.Fatal("nested read mismatch")
	}
}

// Scenario: read_file 超过 1MB → 截断，truncated=true。
func TestRead_Truncates(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("a", maxFileBytes+100)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rt := &readTool{root: root}
	res, err := rt.Invoke(context.Background(), map[string]any{"path": "big.txt"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	m := res.(map[string]any)
	if m["truncated"] != true {
		t.Fatal("truncated = false, want true")
	}
	if len(m["content"].(string)) != maxFileBytes {
		t.Fatalf("content len = %d, want %d", len(m["content"].(string)), maxFileBytes)
	}
}

// Scenario: isWithin 边界——前缀相同但非子目录不误判。
func TestIsWithin(t *testing.T) {
	if !isWithin("/sandbox/a", "/sandbox/a") {
		t.Error("root itself should be within")
	}
	if !isWithin("/sandbox/a", "/sandbox/a/b") {
		t.Error("child should be within")
	}
	if isWithin("/sandbox/a", "/sandbox/ab") {
		t.Error("sibling prefix should NOT be within")
	}
	if isWithin("/sandbox/a", "/sandbox") {
		t.Error("parent should NOT be within")
	}
}
