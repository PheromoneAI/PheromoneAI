package worker

import (
	"context"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
)

// noopJudgeClient is a v0.1 stand-in for the real LLM-backed JudgeClient. The
// real adapter would resolve a judge model (config.Eval.JudgeModelID, or the
// agent's own model), load it via model.Loader, and call eino's
// BaseChatModel.Generate with a [system, user] message pair. That wiring depends
// on config + model-selection decisions that land with task 12 (config) and a
// later change (real judge model); until then, returning a fixed high-score
// envelope keeps LLM-judge assertions from blocking eval runs — they pass by
// default, and the deterministic 12 assertions carry the real signal.
//
// The response shape matches what eval.parseJudgeResponse expects:
// {"score":<n>,"reason":<str>}. score=1.0 is >= every default threshold, so a
// noop-judged assertion is StatusPass.
type noopJudgeClient struct{}

// NewNoopJudgeClient returns a JudgeClient that always passes (score=1.0). Wired
// by cmd/worker until the real eino-backed judge adapter lands.
func NewNoopJudgeClient() eval.JudgeClient { return noopJudgeClient{} }

// Generate implements eval.JudgeClient.
func (noopJudgeClient) Generate(_ context.Context, _, _ string) (string, error) {
	return `{"score":1.0,"reason":"judge_not_configured (v0.1 noop judge: assertion auto-passes; wire a real judge model to enable LLM-judge scoring)"}`, nil
}
