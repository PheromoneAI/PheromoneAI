package worker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// fakeRetriever records Retrieve calls + returns a scripted Memories.
type fakeRetriever struct {
	called   bool
	gotUID   string
	gotAgent string
	gotQuery string
	result   *memory.Memories
	err      error
}

func (r *fakeRetriever) Retrieve(_ context.Context, uid, agentID, query string) (*memory.Memories, error) {
	r.called = true
	r.gotUID = uid
	r.gotAgent = agentID
	r.gotQuery = query
	if r.err != nil {
		return nil, r.err
	}
	return r.result, nil
}

// fakeMiddleware records OnRunEnd calls.
type fakeMiddleware struct {
	called bool
	gotUID string
	gotAID string
	gotTID string
	gotOut string
	gotIn  []memory.Message
}

func (m *fakeMiddleware) OnRunEnd(_ context.Context, p memory.OnRunEndParams) {
	m.called = true
	m.gotUID = p.UID
	m.gotAID = p.AgentID
	m.gotTID = p.ThreadID
	m.gotOut = p.Output
	m.gotIn = p.InputMessages
}

// capturingBuilder returns an agentBuilder that records the agent's SOUL so a
// test can assert memory was injected into it.
func capturingBuilder(events []*adk.AgentEvent, soulSink *string) func(context.Context, agent.AgentRow, model.EinoChatModel, []tool.BaseTool) (adkAgent, error) {
	return func(_ context.Context, ag agent.AgentRow, _ model.EinoChatModel, _ []tool.BaseTool) (adkAgent, error) {
		*soulSink = ag.Soul
		return &scriptedAgent{events: events}, nil
	}
}

func memoryTestRunner(t *testing.T, ags AgentStore, ml ModelLoader, pl PluginLoader) (*Runner, *fakePublisher, *fakeStore) {
	t.Helper()
	return newTestRunner(t, ags, ml, pl)
}

// Scenario: success run with memory enabled → retriever called with uid + first
// user message; SOUL gets the memory section; middleware.OnRunEnd called.
func TestRunner_MemoryInjectsAndEnqueues(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "be helpful"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := memoryTestRunner(t, ags, ml, pl)
	ret := &fakeRetriever{result: &memory.Memories{
		Context: []memory.Memory{{MemoryType: memory.ContextTopOfMind, Content: "user is a developer"}},
		Facts:   []memory.Memory{{Content: "likes python"}},
	}}
	mw := &fakeMiddleware{}
	r.SetMemoryDeps(ret, mw)

	var soulSeen string
	r.agentBuilder = capturingBuilder(
		[]*adk.AgentEvent{{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hello")}}},
		&soulSeen,
	)

	meta, _ := json.Marshal(map[string]any{"uid": "u1"})
	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if !ret.called {
		t.Fatal("retriever should be called on a production run with uid")
	}
	if ret.gotUID != "u1" || ret.gotAgent != "a1" || ret.gotQuery != "hi" {
		t.Errorf("retriever args = uid=%s agent=%s query=%s, want u1/a1/hi", ret.gotUID, ret.gotAgent, ret.gotQuery)
	}
	if !strings.Contains(soulSeen, "## Memory") || !strings.Contains(soulSeen, "likes python") {
		t.Errorf("SOUL should contain injected memory, got: %q", soulSeen)
	}
	if !mw.called {
		t.Fatal("middleware.OnRunEnd should be called on success")
	}
	if mw.gotUID != "u1" || mw.gotAID != "a1" || mw.gotTID != "t1" || mw.gotOut != "hello" {
		t.Errorf("middleware args = %+v", mw)
	}
	if len(mw.gotIn) != 1 || mw.gotIn[0].Content != "hi" {
		t.Errorf("middleware input = %+v, want [hi]", mw.gotIn)
	}
}

// Scenario: failed run → middleware NOT called (no enqueue on failure).
func TestRunner_MemoryNoEnqueueOnFailure(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "s"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := memoryTestRunner(t, ags, ml, pl)
	mw := &fakeMiddleware{}
	r.SetMemoryDeps(&fakeRetriever{result: &memory.Memories{}}, mw)

	// An agent that emits an error event → status=failed.
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Err: context.Canceled},
	})

	meta, _ := json.Marshal(map[string]any{"uid": "u1"})
	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if mw.called {
		t.Error("middleware must NOT be called on a failed run")
	}
}

// Scenario: sandbox run → retriever NOT called (sandbox runs do not pollute memory).
func TestRunner_MemorySkipsSandbox(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusDraft, ModelName: "tm-1", Soul: "s"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := memoryTestRunner(t, ags, ml, pl)
	ret := &fakeRetriever{result: &memory.Memories{}}
	mw := &fakeMiddleware{}
	r.SetMemoryDeps(ret, mw)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hi")}},
	})

	meta, _ := json.Marshal(map[string]any{"sandbox": true, "uid": "u1"})
	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if ret.called {
		t.Error("retriever must NOT be called on a sandbox run")
	}
	if mw.called {
		t.Error("middleware must NOT be called on a sandbox run")
	}
}

// Scenario: eval thread_id prefix → memory skipped.
func TestRunner_MemorySkipsEval(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "s"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := memoryTestRunner(t, ags, ml, pl)
	ret := &fakeRetriever{result: &memory.Memories{}}
	mw := &fakeMiddleware{}
	r.SetMemoryDeps(ret, mw)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hi")}},
	})

	meta, _ := json.Marshal(map[string]any{"uid": "u1"})
	task := Run{RunID: "r1", ThreadID: "eval-scenario-1", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if ret.called || mw.called {
		t.Error("memory hooks must be skipped on an eval- thread")
	}
}

// Scenario: missing uid → retriever skipped (no user to associate memory with).
func TestRunner_MemorySkipsNoUID(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "s"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, _, _ := memoryTestRunner(t, ags, ml, pl)
	ret := &fakeRetriever{result: &memory.Memories{}}
	r.SetMemoryDeps(ret, &fakeMiddleware{})
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hi")}},
	})

	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi")}
	_ = r.Execute(context.Background(), task)

	if ret.called {
		t.Error("retriever must NOT be called when uid is missing")
	}
}

// Scenario: retriever error → run still succeeds (degraded to raw SOUL).
func TestRunner_MemoryRetrieveErrorDegrades(t *testing.T) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "raw soul"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}

	r, pub, store := memoryTestRunner(t, ags, ml, pl)
	ret := &fakeRetriever{err: context.DeadlineExceeded}
	r.SetMemoryDeps(ret, &fakeMiddleware{})

	var soulSeen string
	r.agentBuilder = capturingBuilder(
		[]*adk.AgentEvent{{Output: &adk.AgentOutput{MessageOutput: assistantMsg("ok")}}},
		&soulSeen,
	)

	meta, _ := json.Marshal(map[string]any{"uid": "u1"})
	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"), MetadataJSON: meta}
	_ = r.Execute(context.Background(), task)

	if soulSeen != "raw soul" {
		t.Errorf("SOUL should be unchanged on retriever error, got %q", soulSeen)
	}
	if len(store.updates) != 1 || store.updates[0].Status != StatusSuccess {
		t.Fatalf("run should still succeed on retriever error, updates=%+v", store.updates)
	}
	if pub.endCalls != 1 {
		t.Errorf("PublishEnd = %d, want 1", pub.endCalls)
	}
}

// Ensure the test fakes satisfy the memory interfaces (compile-time).
var (
	_ memory.Retriever  = (*fakeRetriever)(nil)
	_ memory.Middleware = (*fakeMiddleware)(nil)
)
