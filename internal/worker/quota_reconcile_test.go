package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cloudwego/eino/adk"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
)

// fakeReconciler records every Reconcile call.
type fakeReconciler struct {
	calls []ratelimit.ReconcileInput
}

func (f *fakeReconciler) Reconcile(_ context.Context, in ratelimit.ReconcileInput) {
	f.calls = append(f.calls, in)
}

func TestAppendQuotaWarnEvent_NoWarn(t *testing.T) {
	got := appendQuotaWarnEvent(nil, []byte(`{}`))
	if len(got) != 0 {
		t.Errorf("got %d events, want 0", len(got))
	}
}

func TestAppendQuotaWarnEvent_WithWarn(t *testing.T) {
	meta := []byte(`{"quota_warn_dimensions":["rpm","tokens"]}`)
	got := appendQuotaWarnEvent(nil, meta)
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	if got[0].EventType != "quota_warn" {
		t.Errorf("EventType = %q, want quota_warn", got[0].EventType)
	}
	if got[0].Seq != 0 {
		t.Errorf("Seq = %d, want 0 (first event)", got[0].Seq)
	}
	var payload map[string]any
	if err := json.Unmarshal(got[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	dims, _ := payload["dimensions"].([]any)
	if len(dims) != 2 {
		t.Errorf("dimensions = %v, want 2", dims)
	}
}

func TestAppendQuotaWarnEvent_SeqFollowsCollected(t *testing.T) {
	collected := []RunEventRecord{{Seq: 5, EventType: "token", Payload: []byte("{}")}}
	got := appendQuotaWarnEvent(collected, []byte(`{"quota_warn_dimensions":["rpm"]}`))
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
	}
	if got[1].Seq != 6 {
		t.Errorf("Seq = %d, want 6 (follows last 5)", got[1].Seq)
	}
}

// TestRunner_ReconcileOnSuccess verifies the runner calls the reconciler with
// the success status + real token usage after a successful run.
func TestRunner_ReconcileOnSuccess(t *testing.T) {
	_, ags, ml, pl := scriptedTestDeps()
	r, _, store := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hello")}},
	})
	rc := &fakeReconciler{}
	r.SetReconciler(rc)

	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"),
		MetadataJSON: []byte(`{"token_preallocated":1000,"quota_window":"month"}`)}
	_ = r.Execute(context.Background(), task)

	if len(rc.calls) != 1 {
		t.Fatalf("reconcile calls = %d, want 1", len(rc.calls))
	}
	if rc.calls[0].Status != "success" {
		t.Errorf("status = %q, want success", rc.calls[0].Status)
	}
	if rc.calls[0].AgentID != "a1" {
		t.Errorf("agent = %q, want a1", rc.calls[0].AgentID)
	}
	_ = store
}

// TestRunner_ReconcileSandboxSkipped verifies sandbox runs still call Reconcile
// (the Reconciler itself decides to skip based on metadata.sandbox).
func TestRunner_ReconcileCalledEvenForSandbox(t *testing.T) {
	_, ags, ml, pl := scriptedTestDeps()
	r, _, _ := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hello")}},
	})
	rc := &fakeReconciler{}
	r.SetReconciler(rc)

	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"),
		MetadataJSON: []byte(`{"sandbox":true,"token_preallocated":1000,"quota_window":"month"}`)}
	_ = r.Execute(context.Background(), task)
	// Reconcile IS called (the runner does not pre-filter); the reconciler skips.
	if len(rc.calls) != 1 {
		t.Fatalf("reconcile calls = %d, want 1 (reconciler decides skip)", len(rc.calls))
	}
}

// TestRunner_ReconcileNilNoOp verifies a nil reconciler does not panic.
func TestRunner_ReconcileNilNoOp(t *testing.T) {
	_, ags, ml, pl := scriptedTestDeps()
	r, _, _ := newTestRunner(t, ags, ml, pl)
	r.agentBuilder = scriptedBuilder([]*adk.AgentEvent{
		{Output: &adk.AgentOutput{MessageOutput: assistantMsg("hello")}},
	})
	task := Run{RunID: "r1", ThreadID: "t1", AgentID: "a1", Input: mustInput("hi"),
		MetadataJSON: []byte(`{"token_preallocated":1000}`)}
	if err := r.Execute(context.Background(), task); err != nil {
		t.Fatalf("Execute err = %v", err)
	}
}

// scriptedTestDeps returns the common agent/model/plugin fakes for reconciler
// tests (a published agent "a1" with model "tm-1").
func scriptedTestDeps() (agent.AgentRow, AgentStore, ModelLoader, PluginLoader) {
	ag := agent.AgentRow{AgentID: "a1", Name: "n", Status: agent.StatusPublished, ModelName: "tm-1", Soul: "be helpful"}
	ags := &fakeAgentStore{agents: map[string]agent.AgentRow{"a1": ag}}
	ml := &fakeModelLoader{provider: "openai"}
	pl := &fakePluginLoader{caps: &plugin.AgentCapabilities{}}
	return ag, ags, ml, pl
}
