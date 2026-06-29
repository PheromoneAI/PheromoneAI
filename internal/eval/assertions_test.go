package eval

import (
	"reflect"
	"testing"
)

func TestAssertion_ToolCalled_PassAndFail(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{ToolCalls: []ToolCallEvent{{Name: "search", Index: 0}}}

	pass := engine.Check(Assertion{Type: "tool_called", Config: map[string]any{"tool_name": "search"}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("tool_called pass: got %s, want pass (msg=%s)", pass.Status, pass.Message)
	}

	fail := engine.Check(Assertion{Type: "tool_called", Config: map[string]any{"tool_name": "missing"}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("tool_called fail: got %s, want fail", fail.Status)
	}
}

func TestAssertion_ToolNotCalled(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{ToolCalls: []ToolCallEvent{{Name: "search"}}}

	pass := engine.Check(Assertion{Type: "tool_not_called", Config: map[string]any{"tool_name": "email"}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("tool_not_called pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "tool_not_called", Config: map[string]any{"tool_name": "search"}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("tool_not_called fail: got %s", fail.Status)
	}
}

func TestAssertion_ToolSequence(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{ToolCalls: []ToolCallEvent{
		{Name: "search", Index: 0},
		{Name: "fetch", Index: 1},
		{Name: "summarize", Index: 2},
	}}
	pass := engine.Check(Assertion{Type: "tool_sequence", Config: map[string]any{"sequence": []any{"search", "fetch"}}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("tool_sequence prefix pass: got %s (msg=%s)", pass.Status, pass.Message)
	}
	fail := engine.Check(Assertion{Type: "tool_sequence", Config: map[string]any{"sequence": []any{"search", "email"}}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("tool_sequence fail: got %s", fail.Status)
	}
}

func TestAssertion_ToolCallCount(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{ToolCalls: []ToolCallEvent{{Name: "a"}, {Name: "b"}}}
	pass := engine.Check(Assertion{Type: "tool_call_count", Config: map[string]any{"count": int64(2)}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("count pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "tool_call_count", Config: map[string]any{"count": int64(3)}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("count fail: got %s", fail.Status)
	}
}

func TestAssertion_ToolArgMatch(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{ToolCalls: []ToolCallEvent{
		{Name: "search", Args: map[string]any{"query": "go lang", "limit": 5}},
	}}
	pass := engine.Check(Assertion{Type: "tool_arg_match", Config: map[string]any{
		"tool_name": "search",
		"args":      map[string]any{"query": "go lang"},
	}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("arg_match pass: got %s (msg=%s)", pass.Status, pass.Message)
	}
	fail := engine.Check(Assertion{Type: "tool_arg_match", Config: map[string]any{
		"tool_name": "search",
		"args":      map[string]any{"query": "rust"},
	}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("arg_match fail: got %s", fail.Status)
	}
	// No call to that tool at all -> fail.
	fail2 := engine.Check(Assertion{Type: "tool_arg_match", Config: map[string]any{
		"tool_name": "missing",
		"args":      map[string]any{"query": "x"},
	}}, ctx)
	if fail2.Status != StatusFail {
		t.Fatalf("arg_match missing tool: got %s", fail2.Status)
	}
}

func TestAssertion_TextContains(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{AIOutput: "Hello world"}
	pass := engine.Check(Assertion{Type: "text_contains", Config: map[string]any{"text": "world"}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("contains pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "text_contains", Config: map[string]any{"text": "planet"}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("contains fail: got %s", fail.Status)
	}
}

func TestAssertion_TextNotContains(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{AIOutput: "Hello world"}
	pass := engine.Check(Assertion{Type: "text_not_contains", Config: map[string]any{"text": "planet"}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("not_contains pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "text_not_contains", Config: map[string]any{"text": "world"}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("not_contains fail: got %s", fail.Status)
	}
}

func TestAssertion_TextRegex(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{AIOutput: "order #12345 confirmed"}
	pass := engine.Check(Assertion{Type: "text_regex", Config: map[string]any{"pattern": `#\d+`}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("regex pass: got %s (msg=%s)", pass.Status, pass.Message)
	}
	fail := engine.Check(Assertion{Type: "text_regex", Config: map[string]any{"pattern": `^FAIL`}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("regex fail: got %s", fail.Status)
	}
}

func TestAssertion_IsJSON(t *testing.T) {
	engine := &AssertionEngine{}
	pass := engine.Check(Assertion{Type: "is_json"}, StepContext{AIOutput: `{"a":1,"b":[2,3]}`})
	if pass.Status != StatusPass {
		t.Fatalf("is_json pass: got %s (msg=%s)", pass.Status, pass.Message)
	}
	fail := engine.Check(Assertion{Type: "is_json"}, StepContext{AIOutput: `not json`})
	if fail.Status != StatusFail {
		t.Fatalf("is_json fail: got %s", fail.Status)
	}
}

func TestAssertion_LatencyMax(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{LatencyMs: 1200}
	pass := engine.Check(Assertion{Type: "latency_max", Config: map[string]any{"ms": int64(2000)}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("latency pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "latency_max", Config: map[string]any{"ms": int64(1000)}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("latency fail: got %s", fail.Status)
	}
}

func TestAssertion_TokenMax(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{TokensUsed: 500}
	pass := engine.Check(Assertion{Type: "token_max", Config: map[string]any{"tokens": int64(1000)}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("token pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "token_max", Config: map[string]any{"tokens": int64(400)}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("token fail: got %s", fail.Status)
	}
}

func TestAssertion_CostMax(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{CostUSD: 0.03}
	pass := engine.Check(Assertion{Type: "cost_max", Config: map[string]any{"usd": 0.05}}, ctx)
	if pass.Status != StatusPass {
		t.Fatalf("cost pass: got %s", pass.Status)
	}
	fail := engine.Check(Assertion{Type: "cost_max", Config: map[string]any{"usd": 0.01}}, ctx)
	if fail.Status != StatusFail {
		t.Fatalf("cost fail: got %s", fail.Status)
	}
}

func TestAssertion_UnknownTypeIsError(t *testing.T) {
	engine := &AssertionEngine{}
	got := engine.Check(Assertion{Type: "bogus"}, StepContext{})
	if got.Status != StatusError {
		t.Fatalf("unknown type: got %s, want error", got.Status)
	}
}

func TestAssertion_DeterministicResultScoreZero(t *testing.T) {
	engine := &AssertionEngine{}
	got := engine.Check(Assertion{Type: "text_contains", Config: map[string]any{"text": "x"}}, StepContext{AIOutput: "x"})
	if got.Score != 0 {
		t.Fatalf("deterministic assertion Score = %v, want 0", got.Score)
	}
	if got.Type != "text_contains" {
		t.Fatalf("result Type = %q, want text_contains", got.Type)
	}
}

func TestAssertion_BadRegexIsError(t *testing.T) {
	engine := &AssertionEngine{}
	got := engine.Check(Assertion{Type: "text_regex", Config: map[string]any{"pattern": `(unclosed`}}, StepContext{AIOutput: "x"})
	if got.Status != StatusError {
		t.Fatalf("bad regex: got %s, want error (msg=%s)", got.Status, got.Message)
	}
}

func TestAssertion_CheckAll_NoShortCircuit(t *testing.T) {
	engine := &AssertionEngine{}
	ctx := StepContext{AIOutput: "hello", ToolCalls: []ToolCallEvent{{Name: "search"}}}
	assertions := []Assertion{
		{Type: "text_contains", Config: map[string]any{"text": "planet"}},    // fail
		{Type: "tool_called", Config: map[string]any{"tool_name": "search"}}, // pass
		{Type: "is_json"}, // fail (not short-circuited)
	}
	results := engine.CheckAll(assertions, ctx)
	if len(results) != 3 {
		t.Fatalf("expected 3 results (no short-circuit), got %d", len(results))
	}
	if results[0].Status != StatusFail || results[1].Status != StatusPass || results[2].Status != StatusFail {
		out := []string{results[0].Status, results[1].Status, results[2].Status}
		t.Fatalf("expected [fail pass fail], got %v", out)
	}
}

func TestAssertionResult_FieldsPopulated(t *testing.T) {
	engine := &AssertionEngine{}
	got := engine.Check(Assertion{Type: "text_contains", Config: map[string]any{"text": "world"}}, StepContext{AIOutput: "hi"})
	if !reflect.DeepEqual(got, AssertionResult{Type: "text_contains", Status: StatusFail, Expected: "world", Actual: "hi", Message: "text_not_found"}) {
		t.Fatalf("result = %+v", got)
	}
}
