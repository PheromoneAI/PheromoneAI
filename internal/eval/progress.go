package eval

import (
	"context"
)

// Progress event types published to the eval:{eval_run_id}:progress Pub/Sub
// channel. The Gateway SSE endpoint subscribes and forwards each as an SSE frame.
const (
	ProgressStarted           = "started"
	ProgressTestCaseStarted   = "test_case_started"
	ProgressStepStarted       = "step_started"
	ProgressStepCompleted     = "step_completed"
	ProgressTestCaseCompleted = "test_case_completed"
	ProgressCompleted         = "completed"
	ProgressError             = "error"
)

// EvalMessage is one chat turn fed to the StepExecutor. It is the eval-package
// surface; the worker adapter converts to eino schema.Message.
type EvalMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// StepOutcome is the observed result of executing one step through the
// StepExecutor. ToolCalls/AIOutput/Tokens/Latency feed the assertion engine. A
// step that errored is signaled by the ExecuteStep return error (not a field
// here) — the engine skips assertions and marks the step errored.
type StepOutcome struct {
	AIOutput     string
	ToolCalls    []ToolCallEvent
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	LatencyMs    int64
}

// StepExecutor runs one step's messages against the agent and returns the
// observed outcome. The Engine calls it once per step; the worker wires a real
// eino-backed adapter (the worker.Runner path is too coupled to the runs table
// to reuse directly, so eval owns this minimal interface).
type StepExecutor interface {
	ExecuteStep(ctx context.Context, agentID, threadID string, messages []EvalMessage) (StepOutcome, error)
}

// ProgressPublisher emits eval progress events to the
// eval:{eval_run_id}:progress Redis Pub/Sub channel. The eval package owns this
// interface (it does NOT reuse streambridge.Publisher, which writes the
// run:{runID}:stream — eval progress is a separate fire-and-forget channel).
type ProgressPublisher interface {
	PublishProgress(ctx context.Context, evalRunID, eventType string, data []byte) error
}
