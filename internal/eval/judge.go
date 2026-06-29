package eval

import (
	"context"
	"encoding/json"
	"errors"
)

// errJudgeClientBoom is a sentinel used by tests to simulate a judge LLM call
// failure (network, auth, rate-limit, etc.).
var errJudgeClientBoom = errors.New("judge client boom")

// JudgeClient is the minimal LLM surface the Judge needs: one non-streaming
// generate call. The eval package owns this interface so tests can mock it; the
// worker wires a real eino-backed adapter (model.LLMProvider.Chat is a v0.1 stub
// that returns ErrNotImplemented, so the judge goes through eino Generate — see
// worker's eval adapter).
type JudgeClient interface {
	Generate(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// JudgeContext carries the per-step inputs the LLM judges need beyond the
// assertion config: the assistant output under evaluation, the original user
// message, the expected/reference answer, and the agent's SOUL rules.
type JudgeContext struct {
	AIOutput    string
	UserMessage string
	Expected    string
	Soul        string
}

// Judge resolves the 5 LLM-as-Judge assertion types by calling a JudgeClient
// and parsing the {score, reason} envelope.
type Judge struct {
	client JudgeClient
}

// NewJudge returns a Judge backed by the given client.
func NewJudge(client JudgeClient) *Judge {
	return &Judge{client: client}
}

// Evaluate resolves one LLM-judge assertion. Unknown types, client failures,
// and unparseable responses all yield StatusError (never fail the run).
func (j *Judge) Evaluate(ctx context.Context, assertion Assertion, jc JudgeContext) AssertionResult {
	r := AssertionResult{Type: assertion.Type}
	if !IsLLMJudge(assertion.Type) {
		r.Status = StatusError
		r.Message = "not_a_judge_assertion"
		return r
	}
	prompt := buildJudgePrompt(assertion, jc)
	if prompt == "" {
		r.Status = StatusError
		r.Message = "judge_prompt_missing"
		return r
	}
	resp, err := j.client.Generate(ctx, judgeSystemPrompt, prompt)
	if err != nil {
		r.Status = StatusError
		r.Message = "judge_call_failed"
		return r
	}
	env, ok := parseJudgeResponse(resp)
	if !ok {
		r.Status = StatusError
		r.Message = "judge_response_invalid"
		return r
	}
	r.Score = env.Score
	r.Message = env.Reason
	r.Status = judgeStatus(assertion, env.Score)
	return r
}

// EvaluateAll resolves a batch of LLM-judge assertions.
func (j *Judge) EvaluateAll(ctx context.Context, assertions []Assertion, jc JudgeContext) []AssertionResult {
	out := make([]AssertionResult, len(assertions))
	for i, a := range assertions {
		out[i] = j.Evaluate(ctx, a, jc)
	}
	return out
}

func parseJudgeResponse(resp string) (judgeResponseEnvelope, bool) {
	raw := extractJSON(resp)
	if raw == "" {
		return judgeResponseEnvelope{}, false
	}
	var env judgeResponseEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return judgeResponseEnvelope{}, false
	}
	// json.Unmarshal parses a missing score as 0, so distinguish "missing" from
	// "explicit 0" by re-decoding into a map.
	var probe map[string]any
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return judgeResponseEnvelope{}, false
	}
	if _, ok := probe["score"]; !ok {
		return judgeResponseEnvelope{}, false
	}
	return env, true
}

// judgeStatus maps a score to pass/fail against the assertion's threshold.
func judgeStatus(assertion Assertion, score float64) string {
	threshold := judgeDefaultThreshold
	if v, ok := assertion.Config["threshold"]; ok {
		switch x := v.(type) {
		case float64:
			threshold = x
		case int:
			threshold = float64(x)
		case int64:
			threshold = float64(x)
		}
	}
	if score >= threshold {
		return StatusPass
	}
	return StatusFail
}
