package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// --- test fakes ---

type fakeAgentStore struct {
	agents map[string]agent.AgentRow
	err    error
}

func (s *fakeAgentStore) GetAgentByID(_ context.Context, id string) (agent.AgentRow, error) {
	if s.err != nil {
		return agent.AgentRow{}, s.err
	}
	a, ok := s.agents[id]
	if !ok {
		return agent.AgentRow{}, errors.New("not found")
	}
	return a, nil
}

type fakeModelLoader struct {
	model    model.EinoChatModel
	provider string
	err      error
}

func (l *fakeModelLoader) LoadEinoModel(context.Context, string) (model.EinoChatModel, string, error) {
	return l.model, l.provider, l.err
}

type fakePluginLoader struct {
	caps *plugin.AgentCapabilities
	err  error
}

func (l *fakePluginLoader) LoadCapabilities(context.Context, string) (*plugin.AgentCapabilities, error) {
	return l.caps, l.err
}

type fakePublisher struct {
	mu          sync.Mutex
	events      []publishedEvent
	endData     []byte
	endCalls    int
	statusCalls []statusPublish
}

type statusPublish struct {
	runID, status string
}

type publishedEvent struct {
	runID, eventType string
	data             []byte
}

func (p *fakePublisher) Publish(_ context.Context, runID, eventType string, data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, publishedEvent{runID, eventType, data})
	return nil
}
func (p *fakePublisher) PublishEnd(_ context.Context, runID string, endData []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endCalls++
	p.endData = endData
	return nil
}
func (p *fakePublisher) PublishCancel(_ context.Context, _ string) error { return nil }
func (p *fakePublisher) PublishStatus(_ context.Context, runID, status string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.statusCalls = append(p.statusCalls, statusPublish{runID, status})
	return nil
}
func (p *fakePublisher) Close() error { return nil }

// scriptedAgent emits a fixed list of AgentEvents then closes.
type scriptedAgent struct {
	events []*adk.AgentEvent
}

func (a *scriptedAgent) Name(context.Context) string        { return "scripted" }
func (a *scriptedAgent) Description(context.Context) string { return "scripted" }
func (a *scriptedAgent) Run(_ context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	go func() {
		for _, e := range a.events {
			gen.Send(e)
		}
		gen.Close()
	}()
	return iter
}

// assistantMsg builds an assistant MessageVariant with a full message.
func assistantMsg(content string) *adk.MessageVariant {
	return &adk.MessageVariant{
		Role:    schema.Assistant,
		Message: &schema.Message{Role: schema.Assistant, Content: content},
	}
}

func newTestRunner(t *testing.T, ags AgentStore, ml ModelLoader, pl PluginLoader) (*Runner, *fakePublisher, *fakeStore) {
	t.Helper()
	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, ml, pl, pub, sub, nil, store, nil, DefaultRunnerConfig())
	return r, pub, store
}

// scriptedBuilder returns an agentBuilder that ignores the model/tools and
// drives the scripted events. Lets tests exercise Execute without a live LLM.
func scriptedBuilder(events []*adk.AgentEvent) func(context.Context, agent.AgentRow, model.EinoChatModel, []tool.BaseTool) (adkAgent, error) {
	return func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adkAgent, error) {
		return &scriptedAgent{events: events}, nil
	}
}

// Scenario: 正常成功路径——Agent published + 模型加载 + eino agent 推 token →
// status=success + PublishEnd + run_events 落库。
func TestRunner_SuccessPath(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "be helpful"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, pub, store := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hello")}},
	})

	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi")}
	_ = r.Execute(context.Background(), task)

	// Terminal status success written.
	if len(store.updates) != 1 || store.updates[0].Status != StatusSuccess {
		t.Fatalf("updates = %+v, want one success", store.updates)
	}
	// PublishEnd called once.
	if pub.endCalls != 1 {
		t.Fatalf("PublishEnd calls = %d, want 1", pub.endCalls)
	}
	// run_events flushed (the token event was collected).
	if len(store.events["r1"]) == 0 {
		t.Fatal("run_events not flushed")
	}
}

// Scenario: Agent 非 published 且非沙盒 → fail(agent_not_published)。
func TestRunner_NotPublishedFails(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a2", Status: agent.StatusDraft, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a2": ag}}
	r, pub, store := newTestRunner(t, ags, &fakeModelLoader{}, &fakePluginLoader{})

	_ = r.Execute(context.Background(), Run{RunID: "r2", ThreadID: "t2", AgentID: "a2", Input: mustInput("hi")})

	if len(store.updates) != 1 || store.updates[0].Status != StatusFailed {
		t.Fatalf("updates = %+v, want failed", store.updates)
	}
	if store.updates[0].ErrorMessage == nil || *store.updates[0].ErrorMessage != "agent_not_published" {
		t.Fatalf("error_message = %v, want agent_not_published", store.updates[0].ErrorMessage)
	}
	if pub.endCalls != 1 {
		t.Fatalf("PublishEnd = %d, want 1", pub.endCalls)
	}
}

// Scenario: 沙盒 run（metadata_json.sandbox=true）→ draft Agent 仍可执行。
func TestRunner_SandboxBypassesStatusCheck(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a3", Status: agent.StatusDraft, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a3": ag}}
	r, pub, store := newTestRunner(t, ags, &fakeModelLoader{provider: "openai"}, &fakePluginLoader{})
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("sandbox ok")}},
	})
	meta, _ := json.Marshal(map[string]any{"sandbox": true})
	_ = r.Execute(context.Background(), Run{RunID: "r3", ThreadID: "t3", AgentID: "a3", Input: mustInput("hi"), MetadataJSON: meta})

	if len(store.updates) != 1 || store.updates[0].Status != StatusSuccess {
		t.Fatalf("sandbox run updates = %+v, want success", store.updates)
	}
	if pub.endCalls != 1 {
		t.Fatalf("PublishEnd = %d, want 1", pub.endCalls)
	}
}

// Scenario: 模型加载失败 → fail(model_unavailable)。
func TestRunner_ModelLoadFails(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a4", Status: agent.StatusPublished, ModelName: "tm-x"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a4": ag}}
	r, _, store := newTestRunner(t, ags, &fakeModelLoader{err: errors.New("decrypt failed")}, &fakePluginLoader{})
	_ = r.Execute(context.Background(), Run{RunID: "r4", ThreadID: "t4", AgentID: "a4", Input: mustInput("hi")})
	if len(store.updates) != 1 || store.updates[0].Status != StatusFailed {
		t.Fatalf("updates = %+v, want failed", store.updates)
	}
	if store.updates[0].ErrorMessage == nil || *store.updates[0].ErrorMessage == "" {
		t.Fatal("missing model_unavailable error message")
	}
}

// Scenario: cancel 信号 → eino runner ctx done → status=cancelled + 兜底
// CancelRunningRun。
func TestRunner_Cancel(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a5", Status: agent.StatusPublished, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a5": ag}}
	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, &fakeModelLoader{provider: "openai"}, &fakePluginLoader{}, pub, sub, nil, store, nil, DefaultRunnerConfig())
	started := make(chan struct{})
	r.agentBuilder = func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adkAgent, error) {
		return &cancelBlockAgent{started: started}, nil
	}
	go func() {
		<-started
		sub.ch <- struct{}{}
	}()
	_ = r.Execute(context.Background(), Run{RunID: "r5", ThreadID: "t5", AgentID: "a5", Input: mustInput("hi")})
	if len(store.updates) != 1 || store.updates[0].Status != StatusCancelled {
		t.Fatalf("updates = %+v, want cancelled", store.updates)
	}
	if store.cancelOf["r5"] == 0 {
		t.Fatal("CancelRunningRun not called on cancel")
	}
}

// mustMetadata builds a runs.metadata_json payload with the given abort_action.
func mustMetadata(action string) []byte {
	b, _ := json.Marshal(map[string]string{"abort_action": action})
	return b
}

// Scenario: a cancel with abort_action=interrupt (the gateway's
// MarkRunInterrupted wrote it) ends as 'cancelled' via MarkRunFinalState — NOT
// the status='running' UpdateRunStatus path (the row is already 'interrupted').
func TestRunner_CancelWithAbortActionInterrupt(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a6", Status: agent.StatusPublished, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a6": ag}}
	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, &fakeModelLoader{provider: "openai"}, &fakePluginLoader{}, pub, sub, nil, store, nil, DefaultRunnerConfig())
	started := make(chan struct{})
	r.agentBuilder = func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adkAgent, error) {
		return &cancelBlockAgent{started: started}, nil
	}
	go func() {
		<-started
		sub.ch <- struct{}{}
	}()
	_ = r.Execute(context.Background(), Run{
		RunID: "r6", ThreadID: "t6", AgentID: "a6",
		Input: mustInput("hi"), MetadataJSON: mustMetadata(run.ActionInterrupt),
	})

	// MarkRunFinalState(cancelled) called; UpdateRunStatus NOT called (the row is
	// already 'interrupted', not 'running').
	fs, ok := store.finalStates["r6"]
	if !ok {
		t.Fatal("MarkRunFinalState not called for interrupt cancel")
	}
	if fs.status != string(StatusCancelled) {
		t.Errorf("finalState.status = %q, want cancelled", fs.status)
	}
	if fs.errMsg != nil {
		t.Errorf("finalState.errMsg = %v, want nil (interrupt has no error)", *fs.errMsg)
	}
	if len(store.updates) != 0 {
		t.Errorf("UpdateRunStatus called %d times for interrupt cancel, want 0 (use MarkRunFinalState)", len(store.updates))
	}
}

// Scenario: a cancel with abort_action=rollback ends as 'failed' with the
// rollback placeholder message (eino rollback API not yet available).
func TestRunner_CancelWithAbortActionRollback(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a7", Status: agent.StatusPublished, ModelName: "tm-1"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a7": ag}}
	pub := &fakePublisher{}
	store := newFakeStore()
	sub := &fakeCancelSub{ch: make(chan struct{}, 1)}
	r := NewRunner(ags, &fakeModelLoader{provider: "openai"}, &fakePluginLoader{}, pub, sub, nil, store, nil, DefaultRunnerConfig())
	started := make(chan struct{})
	r.agentBuilder = func(_ context.Context, _ agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adkAgent, error) {
		return &cancelBlockAgent{started: started}, nil
	}
	go func() {
		<-started
		sub.ch <- struct{}{}
	}()
	_ = r.Execute(context.Background(), Run{
		RunID: "r7", ThreadID: "t7", AgentID: "a7",
		Input: mustInput("hi"), MetadataJSON: mustMetadata(run.ActionRollback),
	})

	fs, ok := store.finalStates["r7"]
	if !ok {
		t.Fatal("MarkRunFinalState not called for rollback cancel")
	}
	if fs.status != string(StatusFailed) {
		t.Errorf("finalState.status = %q, want failed", fs.status)
	}
	if fs.errMsg == nil || *fs.errMsg != rollbackPlaceholderMsg {
		t.Errorf("finalState.errMsg = %v, want %q", fs.errMsg, rollbackPlaceholderMsg)
	}
}

// --- helpers ---

func mustInput(content string) []byte {
	b, _ := json.Marshal([]map[string]string{{"role": "user", "content": content}})
	return b
}

// cancelBlockAgent blocks Run until ctx cancels, then emits a Canceled error.
type cancelBlockAgent struct{ started chan struct{} }

func (a *cancelBlockAgent) Name(context.Context) string        { return "cb" }
func (a *cancelBlockAgent) Description(context.Context) string { return "cb" }
func (a *cancelBlockAgent) Run(ctx context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	close(a.started)
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	go func() {
		<-ctx.Done()
		gen.Send(&adk.AgentEvent{Err: context.Canceled})
		gen.Close()
	}()
	return iter
}
