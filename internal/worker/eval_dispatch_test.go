package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// mockEvalEngine records the last Run call. It satisfies worker.evalEngine
// (the consumer-side interface declared in runner.go; the real eval.Engine
// satisfies it structurally).
type mockEvalEngine struct {
	mu          sync.Mutex
	runCalled   int
	lastEvalRun string
	lastCtx     context.Context
	retErr      error
}

func (m *mockEvalEngine) Run(ctx context.Context, evalRunID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runCalled++
	m.lastEvalRun = evalRunID
	m.lastCtx = ctx
	return m.retErr
}

// Scenario: Execute 检测 metadata_json.eval_run_id 且 evalEngine 已注入 → 调
// evalEngine.Run，不走默认 eino runner（GetAgentByID 等不应被触碰），触发 run
// 标记 completed（不 PublishEnd、不写 run_events）。
func TestRunner_EvalDispatch_InvokesEngineAndSkipsDefaultRunner(t *testing.T) {
	// agent store that FAILS if touched — proves the default path was skipped.
	ags := &failAgentStore{}
	ml := &failModelLoader{}
	pl := &failPluginLoader{}

	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, ml, pl, pub, sub, nil, store, nil, DefaultRunnerConfig())

	engine := &mockEvalEngine{}
	r.SetEvalEngine(engine)

	meta, _ := json.Marshal(map[string]any{"eval_run_id": "er-1"})
	task := Run{RunID: "r-eval", ThreadID: "t-eval", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}

	if err := r.Execute(context.Background(), task); err != nil {
		t.Fatalf("Execute returned err: %v", err)
	}
	if engine.runCalled != 1 {
		t.Fatalf("evalEngine.Run calls = %d, want 1", engine.runCalled)
	}
	if engine.lastEvalRun != "er-1" {
		t.Fatalf("evalEngine.Run evalRunID = %q, want er-1", engine.lastEvalRun)
	}
	// Trigger run marked completed (WHERE status='running', so 1 update row).
	if len(store.updates) != 1 || store.updates[0].Status != StatusSuccess {
		t.Fatalf("updates = %+v, want one success (completed)", store.updates)
	}
	if store.updates[0].RunID != "r-eval" {
		t.Fatalf("update RunID = %q, want r-eval", store.updates[0].RunID)
	}
	// Spec: eval trigger run does NOT PublishEnd (progress goes to the eval
	// Pub/Sub channel) and does NOT flush run_events.
	if pub.endCalls != 0 {
		t.Fatalf("PublishEnd calls = %d, want 0 (eval trigger run must not PublishEnd)", pub.endCalls)
	}
	if len(store.events["r-eval"]) != 0 {
		t.Fatalf("run_events flushed for eval trigger run, want none")
	}
}

// Scenario: Engine.Run 返回 error → 触发 run 标记 failed（仍不 PublishEnd）。
func TestRunner_EvalDispatch_EngineErrorMarksTriggerRunFailed(t *testing.T) {
	ags := &failAgentStore{}
	ml := &failModelLoader{}
	pl := &failPluginLoader{}
	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, ml, pl, pub, sub, nil, store, nil, DefaultRunnerConfig())

	engine := &mockEvalEngine{retErr: errors.New("eval boom")}
	r.SetEvalEngine(engine)

	meta, _ := json.Marshal(map[string]any{"eval_run_id": "er-2"})
	task := Run{RunID: "r-eval2", ThreadID: "t2", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if len(store.updates) != 1 || store.updates[0].Status != StatusFailed {
		t.Fatalf("updates = %+v, want failed", store.updates)
	}
	if store.updates[0].ErrorMessage == nil || *store.updates[0].ErrorMessage == "" {
		t.Fatal("missing error_message for failed eval trigger run")
	}
	if pub.endCalls != 0 {
		t.Fatalf("PublishEnd = %d, want 0", pub.endCalls)
	}
}

// Scenario: metadata_json 含 eval_run_id 但 evalEngine 未注入 → 走默认 runner
// （向前兼容：旧 worker 二进制不识别 eval run）。
func TestRunner_EvalDispatch_NoEngineFallsBackToDefaultRunner(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Status: agent.StatusPublished, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, pub, store := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("ok")}},
	})
	// No SetEvalEngine → falls through to default runner.

	meta, _ := json.Marshal(map[string]any{"eval_run_id": "er-3"})
	task := Run{RunID: "r3", ThreadID: "t3", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if len(store.updates) != 1 || store.updates[0].Status != StatusSuccess {
		t.Fatalf("default-runner updates = %+v, want success", store.updates)
	}
	if pub.endCalls != 1 {
		t.Fatalf("default-runner PublishEnd = %d, want 1", pub.endCalls)
	}
}

// Scenario: readEvalRunID parses metadata_json.eval_run_id; empty/malformed → "".
func TestReadEvalRunID(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"empty", nil, ""},
		{"malformed", []byte("{not json"), ""},
		{"missing_key", []byte(`{"sandbox":true}`), ""},
		{"non_string", []byte(`{"eval_run_id":123}`), ""},
		{"present", []byte(`{"eval_run_id":"er-9"}`), "er-9"},
		{"with_other_keys", []byte(`{"sandbox":true,"eval_run_id":"er-x"}`), "er-x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := readEvalRunID(c.in); got != c.want {
				t.Fatalf("readEvalRunID(%s) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// --- fail-* helpers: stores/loaders that error if touched (proving a code path
// was skipped). ---

type failAgentStore struct{}

func (failAgentStore) GetAgentByID(context.Context, string) (agent.AgentRow, error) {
	return agent.AgentRow{}, errors.New("failAgentStore: default runner path should not run")
}

type failModelLoader struct{}

func (failModelLoader) LoadEinoModel(context.Context, string) (model.EinoChatModel, string, error) {
	return nil, "", errors.New("failModelLoader: default runner path should not run")
}

type failPluginLoader struct{}

func (failPluginLoader) LoadCapabilities(context.Context, string) (*plugin.AgentCapabilities, error) {
	return nil, errors.New("failPluginLoader: default runner path should not run")
}

// --- compile-time: ensure Runner satisfies eval.StepExecutor ---
// (declared in eval_executor.go; repeated here would duplicate.)

// Scenario: ExecuteStep drains a scripted agent event stream and returns a
// StepOutcome with AIOutput, ToolCalls, and token counts. Proves the worker
// Runner implements eval.StepExecutor end-to-end.
func TestRunner_ExecuteStep_DrainsEventsAndBuildsOutcome(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Status: agent.StatusDraft, ModelName: "tm-1", Soul: "be helpful"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := newTestRunner(t, ags, ml, pl)
	// ToolCalls + ResponseMeta.Usage on the terminal assistant message.
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{
			Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{
				Role: schema.Assistant,
				Message: &schema.Message{
					Role:    schema.Assistant,
					Content: "called the tool",
					ToolCalls: []schema.ToolCall{
						{ID: "tc1", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"go"}`}},
						{ID: "tc2", Type: "function", Function: schema.FunctionCall{Name: "fetch", Arguments: `{"url":"http://x"}`}},
					},
					ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30}},
				},
			}},
		},
	})

	outcome, err := r.ExecuteStep(context.Background(), "a1", "thread-eval-1", []eval.EvalMessage{
		{Role: "user", Content: "hello"},
	})
	if err != nil {
		t.Fatalf("ExecuteStep err: %v", err)
	}
	if outcome.AIOutput != "called the tool" {
		t.Fatalf("AIOutput = %q, want 'called the tool'", outcome.AIOutput)
	}
	if len(outcome.ToolCalls) != 2 {
		t.Fatalf("ToolCalls len = %d, want 2", len(outcome.ToolCalls))
	}
	if outcome.ToolCalls[0].Name != "search" || outcome.ToolCalls[0].Index != 0 {
		t.Fatalf("ToolCalls[0] = %+v, want name=search index=0", outcome.ToolCalls[0])
	}
	if outcome.ToolCalls[1].Name != "fetch" || outcome.ToolCalls[1].Index != 1 {
		t.Fatalf("ToolCalls[1] = %+v, want name=fetch index=1", outcome.ToolCalls[1])
	}
	if q, _ := outcome.ToolCalls[0].Args["q"].(string); q != "go" {
		t.Fatalf("ToolCalls[0].Args[q] = %v, want 'go'", outcome.ToolCalls[0].Args["q"])
	}
	if outcome.TotalTokens != 30 || outcome.InputTokens != 10 || outcome.OutputTokens != 20 {
		t.Fatalf("tokens = in:%d out:%d tot:%d, want 10/20/30", outcome.InputTokens, outcome.OutputTokens, outcome.TotalTokens)
	}
	if outcome.LatencyMs < 0 {
		t.Fatalf("LatencyMs = %d, want >= 0", outcome.LatencyMs)
	}
}

// Scenario: ExecuteStep surfaces an iterator error as its return error (the
// StepOutcome has no Error field — errors go through the return value).
func TestRunner_ExecuteStep_IteratorErrorReturnsError(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Status: agent.StatusPublished, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Err: errors.New("model 500")},
	})

	outcome, err := r.ExecuteStep(context.Background(), "a1", "t1", []eval.EvalMessage{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("ExecuteStep err = nil, want iterator error")
	}
	if outcome.AIOutput != "" {
		t.Fatalf("AIOutput = %q, want empty on error", outcome.AIOutput)
	}
}
