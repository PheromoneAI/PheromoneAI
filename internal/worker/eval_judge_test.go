package worker

import (
	"context"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
)

func TestNoopJudgeClient_PassesJudgeAssertions(t *testing.T) {
	c := NewNoopJudgeClient()
	j := eval.NewJudge(c)
	r := j.Evaluate(context.Background(), eval.Assertion{
		Type:   eval.AssertLLMJudge,
		Config: map[string]any{"criteria": "x", "threshold": 0.7},
	}, eval.JudgeContext{AIOutput: "anything"})
	if r.Status != eval.StatusPass {
		t.Fatalf("noop judge status = %s, want pass (msg=%s)", r.Status, r.Message)
	}
	if r.Score != 1.0 {
		t.Fatalf("noop judge score = %v, want 1.0", r.Score)
	}
	if !strings.Contains(r.Message, "judge_not_configured") {
		t.Fatalf("noop judge message should flag it is a noop: %q", r.Message)
	}
}
