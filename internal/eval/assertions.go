package eval

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// AssertionEngine evaluates the 12 deterministic assertion types against a
// StepContext. LLM-judge assertions are resolved by Judge, not here.
type AssertionEngine struct{}

// Check evaluates a single assertion. An unknown type or malformed config yields
// StatusError rather than failing the run.
// assertionCheckers dispatches each deterministic assertion type to a dedicated
// checker. Splitting per type keeps each function's cyclomatic complexity low
// (gocyclo < 15); the 12-way switch it replaced measured 26.
var assertionCheckers = map[string]func(Assertion, StepContext) AssertionResult{
	AssertToolCalled:      checkToolCalled,
	AssertToolNotCalled:   checkToolNotCalled,
	AssertToolSequence:    checkToolSequence,
	AssertToolCallCount:   checkToolCallCount,
	AssertToolArgMatch:    checkToolArgMatch,
	AssertTextContains:    checkTextContains,
	AssertTextNotContains: checkTextNotContains,
	AssertTextRegex:       checkTextRegex,
	AssertIsJSON:          checkIsJSON,
	AssertLatencyMax:      checkLatencyMax,
	AssertTokenMax:        checkTokenMax,
	AssertCostMax:         checkCostMax,
}

// Check evaluates a single assertion. An unknown type yields StatusError rather
// than failing the run.
func (a *AssertionEngine) Check(assertion Assertion, sc StepContext) AssertionResult {
	fn, ok := assertionCheckers[assertion.Type]
	if !ok {
		return AssertionResult{Type: assertion.Type, Status: StatusError, Message: "unknown_assertion_type"}
	}
	r := fn(assertion, sc)
	r.Type = assertion.Type
	return r
}

func checkToolCalled(assertion Assertion, sc StepContext) AssertionResult {
	name := strConfig(assertion.Config, "tool_name")
	r := AssertionResult{Expected: name, Actual: joinToolNames(sc.ToolCalls)}
	if hasTool(sc.ToolCalls, name) {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "tool_not_called"
	}
	return r
}

func checkToolNotCalled(assertion Assertion, sc StepContext) AssertionResult {
	name := strConfig(assertion.Config, "tool_name")
	r := AssertionResult{Expected: name, Actual: joinToolNames(sc.ToolCalls)}
	if hasTool(sc.ToolCalls, name) {
		r.Status = StatusFail
		r.Message = "tool_was_called"
	} else {
		r.Status = StatusPass
	}
	return r
}

func checkToolSequence(assertion Assertion, sc StepContext) AssertionResult {
	seq := strSliceConfig(assertion.Config, "sequence")
	r := AssertionResult{Expected: strings.Join(seq, ","), Actual: joinToolNames(sc.ToolCalls)}
	if prefixMatch(seq, toolNames(sc.ToolCalls)) {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "sequence_mismatch"
	}
	return r
}

func checkToolCallCount(assertion Assertion, sc StepContext) AssertionResult {
	want := intConfig(assertion.Config, "count")
	got := len(sc.ToolCalls)
	r := AssertionResult{Expected: fmt.Sprintf("%d", want), Actual: fmt.Sprintf("%d", got)}
	if got == want {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "count_mismatch"
	}
	return r
}

func checkToolArgMatch(assertion Assertion, sc StepContext) AssertionResult {
	name := strConfig(assertion.Config, "tool_name")
	wantArgs := mapConfig(assertion.Config, "args")
	r := AssertionResult{Expected: fmt.Sprintf("%s(%v)", name, wantArgs)}
	if argsMatch(sc.ToolCalls, name, wantArgs) {
		r.Status = StatusPass
		r.Actual = "matched"
	} else {
		r.Status = StatusFail
		r.Message = "arg_mismatch"
	}
	return r
}

func checkTextContains(assertion Assertion, sc StepContext) AssertionResult {
	needle := strConfig(assertion.Config, "text")
	r := AssertionResult{Expected: needle, Actual: sc.AIOutput}
	if strings.Contains(sc.AIOutput, needle) {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "text_not_found"
	}
	return r
}

func checkTextNotContains(assertion Assertion, sc StepContext) AssertionResult {
	needle := strConfig(assertion.Config, "text")
	r := AssertionResult{Expected: "not " + needle, Actual: sc.AIOutput}
	if strings.Contains(sc.AIOutput, needle) {
		r.Status = StatusFail
		r.Message = "text_present"
	} else {
		r.Status = StatusPass
	}
	return r
}

func checkTextRegex(assertion Assertion, sc StepContext) AssertionResult {
	pattern := strConfig(assertion.Config, "pattern")
	r := AssertionResult{Expected: pattern}
	re, err := regexp.Compile(pattern)
	if err != nil {
		r.Status = StatusError
		r.Message = "invalid_regex"
		return r
	}
	if re.MatchString(sc.AIOutput) {
		r.Status = StatusPass
		r.Actual = "matched"
	} else {
		r.Status = StatusFail
		r.Message = "regex_no_match"
	}
	return r
}

func checkIsJSON(_ Assertion, sc StepContext) AssertionResult {
	r := AssertionResult{Actual: sc.AIOutput}
	if json.Valid([]byte(sc.AIOutput)) {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "not_json"
	}
	return r
}

func checkLatencyMax(assertion Assertion, sc StepContext) AssertionResult {
	max := int64Config(assertion.Config, "ms")
	r := AssertionResult{Expected: fmt.Sprintf("<=%dms", max), Actual: fmt.Sprintf("%dms", sc.LatencyMs)}
	if sc.LatencyMs <= max {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "latency_exceeded"
	}
	return r
}

func checkTokenMax(assertion Assertion, sc StepContext) AssertionResult {
	max := int64Config(assertion.Config, "tokens")
	r := AssertionResult{Expected: fmt.Sprintf("<=%d", max), Actual: fmt.Sprintf("%d", sc.TokensUsed)}
	if int64(sc.TokensUsed) <= max {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "token_exceeded"
	}
	return r
}

func checkCostMax(assertion Assertion, sc StepContext) AssertionResult {
	max := floatConfig(assertion.Config, "usd")
	r := AssertionResult{Expected: fmt.Sprintf("<=%.4f", max), Actual: fmt.Sprintf("%.4f", sc.CostUSD)}
	if sc.CostUSD <= max {
		r.Status = StatusPass
	} else {
		r.Status = StatusFail
		r.Message = "cost_exceeded"
	}
	return r
}

// CheckAll evaluates every assertion independently — failures do not short-circuit
// so the user sees all dimensions' pass/fail.
func (a *AssertionEngine) CheckAll(assertions []Assertion, sc StepContext) []AssertionResult {
	out := make([]AssertionResult, len(assertions))
	for i, as := range assertions {
		out[i] = a.Check(as, sc)
	}
	return out
}

func hasTool(calls []ToolCallEvent, name string) bool {
	for _, c := range calls {
		if c.Name == name {
			return true
		}
	}
	return false
}

func toolNames(calls []ToolCallEvent) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.Name
	}
	return out
}

func joinToolNames(calls []ToolCallEvent) string {
	return strings.Join(toolNames(calls), ",")
}

// prefixMatch reports whether want is a prefix of got (in order).
func prefixMatch(want, got []string) bool {
	if len(want) > len(got) {
		return false
	}
	for i, w := range want {
		if got[i] != w {
			return false
		}
	}
	return true
}

// argsMatch reports whether any call to `name` has Args that are a superset of
// wantArgs (every wantArgs key equals the call's arg).
func argsMatch(calls []ToolCallEvent, name string, wantArgs map[string]any) bool {
	for _, c := range calls {
		if c.Name != name {
			continue
		}
		ok := true
		for k, v := range wantArgs {
			if !reflect.DeepEqual(c.Args[k], v) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// --- config accessors (JSON-decoded values are string/float64/[]any/map[string]any) ---

func strConfig(c map[string]any, key string) string {
	if c == nil {
		return ""
	}
	v, ok := c[key]
	if !ok {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		return fmt.Sprintf("%v", x)
	}
}

func strSliceConfig(c map[string]any, key string) []string {
	if c == nil {
		return nil
	}
	raw, ok := c[key]
	if !ok {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		} else {
			out = append(out, fmt.Sprintf("%v", e))
		}
	}
	return out
}

func mapConfig(c map[string]any, key string) map[string]any {
	if c == nil {
		return nil
	}
	if v, ok := c[key].(map[string]any); ok {
		return v
	}
	return nil
}

// intConfig reads an integer-ish config value. JSON numbers decode as float64,
// but tests may pass int/int64 directly, so handle both.
func intConfig(c map[string]any, key string) int {
	v, ok := c[key]
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	default:
		return 0
	}
}

func int64Config(c map[string]any, key string) int64 {
	v, ok := c[key]
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	default:
		return 0
	}
}

func floatConfig(c map[string]any, key string) float64 {
	v, ok := c[key]
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return 0
	}
}
