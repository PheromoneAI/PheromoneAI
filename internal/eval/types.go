package eval

// Status values for an AssertionResult.
const (
	StatusPass  = "pass"
	StatusFail  = "fail"
	StatusError = "error"
)

// Assertion is one check applied to a step's outcome. Config carries the
// type-specific parameters (e.g. tool_name, text, ms, pattern).
type Assertion struct {
	Type   string         `json:"type"`
	Config map[string]any `json:"config,omitempty"`
}

// ToolCallEvent is one tool invocation observed during a step, in order.
type ToolCallEvent struct {
	Name  string         `json:"name"`
	Args  map[string]any `json:"args,omitempty"`
	Index int            `json:"index"`
}

// StepContext is the observed outcome of executing one step, against which
// assertions are evaluated.
type StepContext struct {
	ToolCalls  []ToolCallEvent
	AIOutput   string
	LatencyMs  int64
	TokensUsed int32
	CostUSD    float64
}

// AssertionResult is the outcome of one assertion. Score is non-zero only for
// LLM-judge assertions; deterministic assertions always have Score=0.
type AssertionResult struct {
	Type     string  `json:"type"`
	Status   string  `json:"status"`
	Expected string  `json:"expected,omitempty"`
	Actual   string  `json:"actual,omitempty"`
	Message  string  `json:"message,omitempty"`
	Score    float64 `json:"score,omitempty"`
}

// AssertionType constants — the 12 deterministic assertions. The 5 LLM-judge
// types live in judge.go. ValidAssertionTypes is the full 17-element set used by
// scenario validation.
const (
	AssertToolCalled      = "tool_called"
	AssertToolNotCalled   = "tool_not_called"
	AssertToolSequence    = "tool_sequence"
	AssertToolCallCount   = "tool_call_count"
	AssertToolArgMatch    = "tool_arg_match"
	AssertTextContains    = "text_contains"
	AssertTextNotContains = "text_not_contains"
	AssertTextRegex       = "text_regex"
	AssertIsJSON          = "is_json"
	AssertLatencyMax      = "latency_max"
	AssertTokenMax        = "token_max"
	AssertCostMax         = "cost_max"
	// LLM-judge types (implemented in judge.go).
	AssertLLMJudge       = "llm_judge"
	AssertSimilarity     = "similarity"
	AssertFactuality     = "factuality"
	AssertSoulCompliance = "soul_compliance"
	AssertRefusalCheck   = "refusal_check"
)

// ValidAssertionTypes is the complete legal assertion type set (12
// deterministic + 5 LLM-judge). Scenario validation rejects types outside it.
var ValidAssertionTypes = map[string]bool{
	AssertToolCalled: true, AssertToolNotCalled: true, AssertToolSequence: true,
	AssertToolCallCount: true, AssertToolArgMatch: true,
	AssertTextContains: true, AssertTextNotContains: true, AssertTextRegex: true,
	AssertIsJSON: true, AssertLatencyMax: true, AssertTokenMax: true, AssertCostMax: true,
	AssertLLMJudge: true, AssertSimilarity: true, AssertFactuality: true,
	AssertSoulCompliance: true, AssertRefusalCheck: true,
}

// IsLLMJudge reports whether an assertion type is one of the 5 LLM-judge kinds
// (resolved by Judge, not AssertionEngine).
func IsLLMJudge(t string) bool {
	switch t {
	case AssertLLMJudge, AssertSimilarity, AssertFactuality, AssertSoulCompliance, AssertRefusalCheck:
		return true
	}
	return false
}

// ClampInt32 converts an int to int32 without overflow (gosec G115). Eval
// counts (test cases, steps, indices, page sizes) are bounded well under int32,
// so clamping to MaxInt32 is a safe no-op in practice — same pattern as
// internal/worker.clampInt32.
func ClampInt32(n int) int32 {
	if n > 2147483647 {
		return 2147483647
	}
	if n < -2147483648 {
		return -2147483648
	}
	return int32(n)
}
