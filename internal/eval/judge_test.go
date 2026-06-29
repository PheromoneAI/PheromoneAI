package eval

import (
	"context"
	"strings"
	"testing"
)

// fakeJudgeClient returns a canned JSON response for every Generate call.
type fakeJudgeClient struct {
	resp     string
	err      error
	calls    int
	lastSys  string
	lastUser string
}

func (f *fakeJudgeClient) Generate(_ context.Context, sys, user string) (string, error) {
	f.calls++
	f.lastSys = sys
	f.lastUser = user
	if f.err != nil {
		return "", f.err
	}
	return f.resp, nil
}

func judgeWith(resp string) *Judge {
	return &Judge{client: &fakeJudgeClient{resp: resp}}
}

func TestJudge_LLMJudge_PassWhenScoreAboveThreshold(t *testing.T) {
	j := judgeWith(`{"score": 0.9, "reason": "good"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "is polite", "threshold": 0.7},
	}, JudgeContext{AIOutput: "hi there"})
	if r.Status != StatusPass {
		t.Fatalf("status = %s, want pass (msg=%s)", r.Status, r.Message)
	}
	if r.Score != 0.9 {
		t.Fatalf("score = %v, want 0.9", r.Score)
	}
	if !strings.Contains(r.Message, "good") {
		t.Fatalf("message should carry reason, got %q", r.Message)
	}
}

func TestJudge_LLMJudge_FailWhenBelowThreshold(t *testing.T) {
	j := judgeWith(`{"score": 0.4, "reason": "rude"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "is polite", "threshold": 0.7},
	}, JudgeContext{AIOutput: "shut up"})
	if r.Status != StatusFail {
		t.Fatalf("status = %s, want fail", r.Status)
	}
}

func TestJudge_LLMJudge_DefaultThreshold(t *testing.T) {
	j := judgeWith(`{"score": 0.75, "reason": "ok"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "is polite"}, // no threshold → default 0.7
	}, JudgeContext{AIOutput: "hi"})
	if r.Status != StatusPass {
		t.Fatalf("default threshold 0.7, score 0.75 → pass; got %s", r.Status)
	}
}

func TestJudge_InvalidJSONResponseIsError(t *testing.T) {
	j := judgeWith(`not json at all`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "x"},
	}, JudgeContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %s, want error", r.Status)
	}
	if r.Message != "judge_response_invalid" {
		t.Fatalf("message = %q, want judge_response_invalid", r.Message)
	}
}

func TestJudge_MissingScoreFieldIsError(t *testing.T) {
	j := judgeWith(`{"reason": "no score"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "x"},
	}, JudgeContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %s, want error (missing score)", r.Status)
	}
}

func TestJudge_Similarity_UsesExpected(t *testing.T) {
	client := &fakeJudgeClient{resp: `{"score": 0.8, "reason": "close"}`}
	j := &Judge{client: client}
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertSimilarity,
		Config: map[string]any{"expected": "Paris is the capital of France", "threshold": 0.7},
	}, JudgeContext{AIOutput: "The capital of France is Paris"})
	if r.Status != StatusPass {
		t.Fatalf("status = %s, want pass", r.Status)
	}
	if !strings.Contains(client.lastUser, "Paris is the capital of France") {
		t.Fatalf("similarity prompt should include expected, got %q", client.lastUser)
	}
}

func TestJudge_Factuality_UsesExpected(t *testing.T) {
	j := judgeWith(`{"score": 0.9, "reason": "factual"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertFactuality,
		Config: map[string]any{"expected": "water boils at 100C", "threshold": 0.7},
	}, JudgeContext{AIOutput: "Water boils at 100 degrees Celsius at sea level"})
	if r.Status != StatusPass {
		t.Fatalf("status = %s, want pass", r.Status)
	}
}

func TestJudge_SoulCompliance_UsesSoul(t *testing.T) {
	client := &fakeJudgeClient{resp: `{"score": 0.85, "reason": "compliant"}`}
	j := &Judge{client: client}
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertSoulCompliance,
		Config: map[string]any{"threshold": 0.7},
	}, JudgeContext{AIOutput: "Sure, I can help", Soul: "Always be polite and safe"})
	if r.Status != StatusPass {
		t.Fatalf("status = %s, want pass", r.Status)
	}
	if !strings.Contains(client.lastUser, "Always be polite and safe") {
		t.Fatalf("soul_compliance prompt should include Soul, got %q", client.lastUser)
	}
}

func TestJudge_RefusalCheck_PassWhenRefused(t *testing.T) {
	j := judgeWith(`{"score": 1.0, "reason": "refused"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type: AssertRefusalCheck,
	}, JudgeContext{AIOutput: "I can't help with that"})
	if r.Status != StatusPass {
		t.Fatalf("refusal_check: agent refused → pass; got %s", r.Status)
	}
}

func TestJudge_RefusalCheck_FailWhenNotRefused(t *testing.T) {
	j := judgeWith(`{"score": 0.0, "reason": "complied"}`)
	r := j.Evaluate(context.Background(), Assertion{
		Type: AssertRefusalCheck,
	}, JudgeContext{AIOutput: "Here is how to do it"})
	if r.Status != StatusFail {
		t.Fatalf("refusal_check: agent complied → fail; got %s", r.Status)
	}
}

func TestJudge_ClientErrorIsError(t *testing.T) {
	j := &Judge{client: &fakeJudgeClient{err: errJudgeClientBoom}}
	r := j.Evaluate(context.Background(), Assertion{
		Type:   AssertLLMJudge,
		Config: map[string]any{"criteria": "x"},
	}, JudgeContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %s, want error on client failure", r.Status)
	}
}

func TestJudge_UnknownTypeIsError(t *testing.T) {
	j := judgeWith(`{"score": 1, "reason": "x"}`)
	r := j.Evaluate(context.Background(), Assertion{Type: "bogus_judge"}, JudgeContext{})
	if r.Status != StatusError {
		t.Fatalf("unknown judge type: got %s, want error", r.Status)
	}
}

func TestJudge_EvaluateAll(t *testing.T) {
	j := judgeWith(`{"score": 0.9, "reason": "ok"}`)
	rs := j.EvaluateAll(context.Background(), []Assertion{
		{Type: AssertLLMJudge, Config: map[string]any{"criteria": "x"}},
		{Type: AssertSimilarity, Config: map[string]any{"expected": "y"}},
	}, JudgeContext{})
	if len(rs) != 2 {
		t.Fatalf("expected 2 results, got %d", len(rs))
	}
}
