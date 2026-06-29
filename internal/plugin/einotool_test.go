package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// echoTool is a minimal plugin.Tool for adapter tests: it echoes args back as
// the result, recording what it received.
type echoTool struct {
	name string
	last map[string]any
}

func (e *echoTool) Name() string        { return e.name }
func (e *echoTool) Description() string { return "echo args back" }
func (e *echoTool) Invoke(_ context.Context, args map[string]any) (any, error) {
	e.last = args
	return map[string]any{"echoed": args}, nil
}

// errTool always fails Invoke.
type errTool struct{}

func (errTool) Name() string        { return "boom" }
func (errTool) Description() string { return "always fails" }
func (errTool) Invoke(context.Context, map[string]any) (any, error) {
	return nil, errors.New("kaboom")
}

// Scenario: Info 暴露 name + description 给 eino。
func TestEinoTool_Info(t *testing.T) {
	et := NewEinoTool(&echoTool{name: "echo"})
	info, err := et.Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "echo" || info.Desc != "echo args back" {
		t.Fatalf("info = %+v", info)
	}
}

// Scenario: 正常 Invoke——JSON args 解码为 map，结果编码回 JSON string。
func TestEinoTool_InvokeSuccess(t *testing.T) {
	inner := &echoTool{name: "echo"}
	et := NewEinoTool(inner)
	out, err := et.InvokableRun(context.Background(), `{"url":"https://x","n":3}`, nil...)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if inner.last["url"] != "https://x" {
		t.Fatalf("args passed through = %v", inner.last)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("result not JSON: %v (out=%s)", err, out)
	}
	echoed, _ := got["echoed"].(map[string]any)
	if echoed["url"] != "https://x" {
		t.Fatalf("echoed = %v", got)
	}
}

// Scenario: Tool Invoke 错误 → is_error tool_result JSON string（不返回 error，
// 不 fail run，由 LLM 决定后续）。
func TestEinoTool_InvokeErrorWrapped(t *testing.T) {
	et := NewEinoTool(errTool{})
	out, err := et.InvokableRun(context.Background(), `{}`, nil...)
	if err != nil {
		t.Fatalf("tool error must NOT be returned as Go error (run must not fail): %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("error result not JSON: %v (out=%s)", err, out)
	}
	if got["is_error"] != true {
		t.Fatalf("is_error = %v, want true", got["is_error"])
	}
	if got["error"] != "kaboom" {
		t.Fatalf("error = %v", got["error"])
	}
}

// Scenario: 模型发了非法 JSON 参数 → is_error tool_result（不 fail run）。
func TestEinoTool_InvalidJSONArgs(t *testing.T) {
	et := NewEinoTool(&echoTool{name: "echo"})
	out, err := et.InvokableRun(context.Background(), `not json`, nil...)
	if err != nil {
		t.Fatalf("invalid args must NOT fail run: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("out not JSON: %v", err)
	}
	if got["is_error"] != true {
		t.Fatalf("is_error = %v, want true for invalid args", got["is_error"])
	}
}

// Scenario: 空 JSON 参数 → Invoke 收到空 map（不 panic）。
func TestEinoTool_EmptyArgs(t *testing.T) {
	inner := &echoTool{name: "echo"}
	et := NewEinoTool(inner)
	if _, err := et.InvokableRun(context.Background(), ``, nil...); err != nil {
		t.Fatalf("empty args: %v", err)
	}
	if inner.last == nil {
		t.Fatal("Invoke not called with empty map")
	}
}

// Scenario: NewEinoTools 批量包装并满足 tool.BaseTool 切片。
func TestNewEinoTools(t *testing.T) {
	ts := []Tool{&echoTool{name: "a"}, &echoTool{name: "b"}}
	out := NewEinoTools(ts)
	if len(out) != 2 {
		t.Fatalf("len = %d, want 2", len(out))
	}
}
