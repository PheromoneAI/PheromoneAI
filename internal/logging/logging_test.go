package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// newTestHandler builds the same wrapper stack Init uses, writing to buf.
func newTestHandler(buf *bytes.Buffer, level slog.Level) slog.Handler {
	base := slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: level})
	return &fixedFieldsHandler{
		service: "pheromoneai-test",
		version: "v0.1.0",
		inner: &traceHandler{
			inner: &redactHandler{inner: base},
		},
	}
}

func logLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	out := buf.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 || lines[len(lines)-1] == "" {
		t.Fatalf("no log output in buffer: %q", out)
	}
	last := lines[len(lines)-1]
	var m map[string]any
	if err := json.Unmarshal([]byte(last), &m); err != nil {
		t.Fatalf("unmarshal log line %q: %v", last, err)
	}
	return m
}

// Scenario: 脱敏触发 — api_key 值替换为 ***redacted***，key 名保留。
func TestRedact_SecretValue(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	l := slog.New(h)
	l.Info("auth", "api_key", "sk-real-key")

	m := logLine(t, &buf)
	if m["api_key"] != "***redacted***" {
		t.Errorf("api_key = %v, want ***redacted***", m["api_key"])
	}
	if _, ok := m["api_key"]; !ok {
		t.Error("api_key key should be preserved")
	}
}

// Scenario: 敏感词列表 — 多种 key 命中。
func TestRedact_KeywordVariants(t *testing.T) {
	cases := map[string]bool{
		"password":      true,
		"db_password":   true,
		"secret":        true,
		"jwt_secret":    true,
		"api_key":       true,
		"apikey":        true,
		"token":         true,
		"access_token":  true,
		"refresh_token": true,
		"access_key":    true,
		"host":          false,
		"port":          false,
		"user":          false,
	}
	for key, shouldRedact := range cases {
		var buf bytes.Buffer
		h := newTestHandler(&buf, slog.LevelInfo)
		slog.New(h).Info("test", key, "v")

		m := logLine(t, &buf)
		got := m[key]
		if shouldRedact {
			if got != "***redacted***" {
				t.Errorf("key %q: got %v, want ***redacted***", key, got)
			}
		} else {
			if got == "***redacted***" {
				t.Errorf("key %q: should NOT be redacted", key)
			}
		}
	}
}

// Scenario: 嵌套结构脱敏 — Group 内字段也脱敏。
func TestRedact_NestedGroup(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	l := slog.New(h)
	l.Info("config", slog.Group("auth", "jwt_secret", "xxx", "user", "alice"))

	m := logLine(t, &buf)
	grp, ok := m["auth"].(map[string]any)
	if !ok {
		t.Fatalf("auth should be a group, got %T", m["auth"])
	}
	if grp["jwt_secret"] != "***redacted***" {
		t.Errorf("auth.jwt_secret = %v, want ***redacted***", grp["jwt_secret"])
	}
	if grp["user"] != "alice" {
		t.Errorf("auth.user = %v, want alice", grp["user"])
	}
}

// Scenario: 日志级别过滤 — level=info 时 DEBUG 不输出。
func TestLevelFilter_DebugSuppressed(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	l := slog.New(h)
	l.Debug("should not appear")
	l.Info("should appear")

	m := logLine(t, &buf)
	if m["msg"] != "should appear" {
		t.Errorf("msg = %v, want 'should appear'", m["msg"])
	}
	if strings.Contains(buf.String(), "should not appear") {
		t.Error("DEBUG line should not be in output")
	}
}

// Scenario: 固定字段 — service / version 出现在每条日志。
func TestFixedFields(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	slog.New(h).Info("run started", "run_id", "abc")

	m := logLine(t, &buf)
	if m["service"] != "pheromoneai-test" {
		t.Errorf("service = %v, want pheromoneai-test", m["service"])
	}
	if m["version"] != "v0.1.0" {
		t.Errorf("version = %v, want v0.1.0", m["version"])
	}
	if m["msg"] != "run started" {
		t.Errorf("msg = %v, want 'run started'", m["msg"])
	}
	if m["run_id"] != "abc" {
		t.Errorf("run_id = %v, want abc", m["run_id"])
	}
}

// Scenario: trace 注入 — InjectTraceContext 后日志含 trace_id/span_id。
func TestTraceHandler_Inject(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	l := slog.New(h)

	ctx := InjectTraceContext(context.Background(), "trace-abc", "span-def")
	l.InfoContext(ctx, "handled")

	m := logLine(t, &buf)
	if m["trace_id"] != "trace-abc" {
		t.Errorf("trace_id = %v, want trace-abc", m["trace_id"])
	}
	if m["span_id"] != "span-def" {
		t.Errorf("span_id = %v, want span-def", m["span_id"])
	}
}

// Scenario: 缺省回退 — FromContext 在无注入 logger 时返回全局 logger。
func TestFromContext_Fallback(t *testing.T) {
	l := FromContext(context.Background())
	if l == nil {
		t.Fatal("FromContext returned nil")
	}
	// Should be the global/default logger, not panic.
	l.Info("fallback ok")
}

// Scenario: WithContext / FromContext 往返。
func TestContextLogger_RoundTrip(t *testing.T) {
	var buf bytes.Buffer
	h := newTestHandler(&buf, slog.LevelInfo)
	named := slog.New(h).With("request_id", "req-1")

	ctx := WithContext(context.Background(), named)
	got := FromContext(ctx)
	got.Info("served")

	m := logLine(t, &buf)
	if m["request_id"] != "req-1" {
		t.Errorf("request_id = %v, want req-1", m["request_id"])
	}
}

// Scenario: 不支持的 format → Init 返回错误。
func TestInit_UnsupportedFormat(t *testing.T) {
	err := Init(Options{
		Service: "pheromoneai-test",
		Version: "v0.1.0",
		Level:   "info",
		Format:  "xml",
		Output:  "stdout",
	})
	if err == nil {
		t.Fatal("expected error for unsupported format xml, got nil")
	}
	if !strings.Contains(err.Error(), "format") {
		t.Errorf("error %q should mention format", err.Error())
	}
}

// Scenario: 不支持的 level → Init 返回错误。
func TestInit_UnsupportedLevel(t *testing.T) {
	err := Init(Options{
		Service: "pheromoneai-test",
		Version: "v0.1.0",
		Level:   "verbose",
		Format:  "json",
		Output:  "stdout",
	})
	if err == nil {
		t.Fatal("expected error for unsupported level verbose, got nil")
	}
}

// Scenario: 不支持的 output → Init 返回错误。
func TestInit_UnsupportedOutput(t *testing.T) {
	err := Init(Options{
		Service: "pheromoneai-test",
		Version: "v0.1.0",
		Level:   "info",
		Format:  "json",
		Output:  "syslog",
	})
	if err == nil {
		t.Fatal("expected error for unsupported output syslog, got nil")
	}
}

// Scenario: Init 缺 service → 错误。
func TestInit_MissingService(t *testing.T) {
	err := Init(Options{
		Version: "v0.1.0",
		Level:   "info",
		Format:  "json",
		Output:  "stdout",
	})
	if err == nil {
		t.Fatal("expected error for missing service, got nil")
	}
}
