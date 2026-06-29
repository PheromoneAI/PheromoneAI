package eval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// --- fakes ---

type fakeEvalStore struct {
	mu         sync.Mutex
	runs       map[string]*EvalRunDTO
	results    map[string]*RunResultDTO   // result_id
	stepRes    map[string]*StepResultDTO  // step_result_id
	stepsByRun map[string][]StepResultDTO // eval_run_id -> steps (in insert order)
	scenarios  map[string]ScenarioDTO

	runFinalized   string // status written by FinalizeEvalRun
	runCancelled   bool
	cancelReason   string
	markRunningHit bool
	finalizeInput  FinalizeEvalRunInput
}

func newFakeEvalStore() *fakeEvalStore {
	return &fakeEvalStore{
		runs: map[string]*EvalRunDTO{}, results: map[string]*RunResultDTO{},
		stepRes: map[string]*StepResultDTO{}, stepsByRun: map[string][]StepResultDTO{},
		scenarios: map[string]ScenarioDTO{},
	}
}

// Scenario helpers for test setup.
func (f *fakeEvalStore) seedScenario(s ScenarioDTO) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scenarios[s.ScenarioID] = s
}
func (f *fakeEvalStore) seedRun(r EvalRunDTO) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs[r.EvalRunID] = &r
}

// Methods used by the engine — real-ish behavior.
func (f *fakeEvalStore) GetEvalRun(_ context.Context, id string) (EvalRunDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.runs[id]
	if !ok {
		return EvalRunDTO{}, ErrEvalRunNotFound
	}
	return *r, nil
}
func (f *fakeEvalStore) GetScenario(_ context.Context, id string) (ScenarioDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.scenarios[id]
	if !ok {
		return ScenarioDTO{}, ErrScenarioNotFound
	}
	return s, nil
}
func (f *fakeEvalStore) MarkEvalRunRunning(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[id]; ok && r.Status == RunStatusPending {
		r.Status = RunStatusRunning
		f.markRunningHit = true
	}
	return nil
}
func (f *fakeEvalStore) CreateEvalRunResult(_ context.Context, resultID, evalRunID string, idx int32, vars map[string]any) (RunResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := RunResultDTO{ResultID: resultID, EvalRunID: evalRunID, TestIndex: idx, InputVars: vars, Status: ResultStatusPending}
	f.results[resultID] = &r
	return r, nil
}
func (f *fakeEvalStore) UpdateEvalRunResult(_ context.Context, resultID, status string, total, passed, failed, tokens int32, dur int64, threadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.results[resultID]; ok {
		r.Status = status
		r.TotalSteps = total
		r.PassedSteps = passed
		r.FailedSteps = failed
		r.TotalTokens = tokens
		r.DurationMs = dur
		r.ThreadID = threadID
	}
	return nil
}
func (f *fakeEvalStore) CreateEvalStepResult(_ context.Context, stepResultID, resultID string, order int32, desc, msg string) (StepResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := StepResultDTO{StepResultID: stepResultID, ResultID: resultID, StepOrder: order, StepDescription: desc, UserMessage: msg, Status: ResultStatusPending}
	f.stepRes[stepResultID] = &s
	// Track by run via the result's eval_run_id (looked up below lazily).
	return s, nil
}
func (f *fakeEvalStore) trackStepForRun(resultID string, s StepResultDTO) {
	for _, r := range f.results {
		if r.ResultID == resultID {
			f.stepsByRun[r.EvalRunID] = append(f.stepsByRun[r.EvalRunID], s)
			return
		}
	}
}
func (f *fakeEvalStore) UpdateEvalStepResult(_ context.Context, in StepResultDTO) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.stepRes[in.StepResultID]; ok {
		*s = in
		f.trackStepForRun(in.ResultID, in)
	}
	return nil
}
func (f *fakeEvalStore) FinalizeEvalRun(_ context.Context, in FinalizeEvalRunInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[in.EvalRunID]; ok {
		r.Status = in.Status
		r.PassedTestCases = in.PassedTestCases
		r.FailedTestCases = in.FailedTestCases
		r.ErrorTestCases = in.ErrorTestCases
		r.PassedSteps = in.PassedSteps
		r.FailedSteps = in.FailedSteps
		r.TotalTokens = in.TotalTokens
		r.TotalDurationMs = in.TotalDurationMs
		f.runFinalized = in.Status
		f.finalizeInput = in
	}
	return nil
}
func (f *fakeEvalStore) MarkEvalRunCancelled(_ context.Context, id, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[id]; ok {
		r.Status = RunStatusCancelled
	}
	f.runCancelled = true
	f.cancelReason = reason
	return nil
}

// Methods NOT used by the engine — no-op stubs to satisfy the interface.
func (f *fakeEvalStore) GetScenarioAgentID(_ context.Context, _ string) (string, error) {
	return "", nil
}
func (f *fakeEvalStore) ListScenariosByAgent(_ context.Context, _ string) ([]ScenarioDTO, error) {
	return nil, nil
}
func (f *fakeEvalStore) CreateScenario(_ context.Context, _ CreateScenarioInput) (ScenarioDTO, error) {
	return ScenarioDTO{}, nil
}
func (f *fakeEvalStore) CreateEvalRun(_ context.Context, _ CreateEvalRunInput) (EvalRunDTO, error) {
	return EvalRunDTO{}, nil
}
func (f *fakeEvalStore) UpdateScenario(_ context.Context, _ string, _ CreateScenarioInput) (ScenarioDTO, error) {
	return ScenarioDTO{}, nil
}
func (f *fakeEvalStore) DeleteScenario(_ context.Context, _ string) error { return nil }
func (f *fakeEvalStore) DuplicateScenario(_ context.Context, _, _, _, _, _ string) (ScenarioDTO, error) {
	return ScenarioDTO{}, nil
}
func (f *fakeEvalStore) GetEvalRunAgentID(_ context.Context, _ string) (string, error) {
	return "", nil
}
func (f *fakeEvalStore) ListEvalRunsByAgent(_ context.Context, _, _ string, _, _ int32) ([]EvalRunDTO, error) {
	return nil, nil
}
func (f *fakeEvalStore) CountEvalRunsByAgent(_ context.Context, _, _ string) (int32, error) {
	return 0, nil
}
func (f *fakeEvalStore) GetEvalRunResults(_ context.Context, _ string) ([]RunResultDTO, error) {
	return nil, nil
}
func (f *fakeEvalStore) GetEvalStepResultsByResult(_ context.Context, _ string) ([]StepResultDTO, error) {
	return nil, nil
}
func (f *fakeEvalStore) GetEvalStepResultsByRun(_ context.Context, id string) ([]StepResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]StepResultDTO, len(f.stepsByRun[id]))
	copy(out, f.stepsByRun[id])
	return out, nil
}
func (f *fakeEvalStore) CreateShareLink(_ context.Context, _ ShareLinkDTO) (ShareLinkDTO, error) {
	return ShareLinkDTO{}, nil
}
func (f *fakeEvalStore) GetShareLink(_ context.Context, _ string) (ShareLinkDTO, error) {
	return ShareLinkDTO{}, nil
}
func (f *fakeEvalStore) IncrementShareAccess(_ context.Context, _ string) error { return nil }
func (f *fakeEvalStore) ListTemplates(_ context.Context, _, _ string) ([]TemplateDTO, error) {
	return nil, nil
}
func (f *fakeEvalStore) GetTemplate(_ context.Context, _ string) (TemplateDTO, error) {
	return TemplateDTO{}, nil
}
func (f *fakeEvalStore) CreateTemplate(_ context.Context, _ TemplateDTO) (TemplateDTO, error) {
	return TemplateDTO{}, nil
}
func (f *fakeEvalStore) IncrementTemplateUsage(_ context.Context, _ string) error { return nil }
func (f *fakeEvalStore) DeleteTemplate(_ context.Context, _ string) error         { return nil }

type fakeStepExecutor struct {
	mu          sync.Mutex
	calls       []stepCall
	script      map[string]StepOutcome // keyed by userMessage
	def         StepOutcome
	execErr     error              // if set, returned as the ExecuteStep error
	onFirstCall context.CancelFunc // if set, fired before the first ExecuteStep returns
	called      bool
}
type stepCall struct {
	agentID  string
	threadID string
	messages []EvalMessage
}

func (e *fakeStepExecutor) ExecuteStep(_ context.Context, agentID, threadID string, messages []EvalMessage) (StepOutcome, error) {
	e.mu.Lock()
	e.calls = append(e.calls, stepCall{agentID, threadID, messages})
	first := !e.called
	e.called = true
	onFirst := e.onFirstCall
	def := e.def
	err := e.execErr
	e.mu.Unlock()
	if first && onFirst != nil {
		onFirst()
	}
	if err != nil {
		return StepOutcome{}, err
	}
	// Match the last user message against the script.
	if len(messages) > 0 {
		last := messages[len(messages)-1].Content
		if s, ok := e.script[last]; ok {
			return s, nil
		}
	}
	return def, nil
}

type fakeProgressPublisher struct {
	mu     sync.Mutex
	events []progressEvent
}
type progressEvent struct {
	evalRunID string
	eventType string
	data      string
}

func (p *fakeProgressPublisher) PublishProgress(_ context.Context, evalRunID, eventType string, data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, progressEvent{evalRunID, eventType, string(data)})
	return nil
}
func (p *fakeProgressPublisher) eventTypes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.events))
	for i, e := range p.events {
		out[i] = e.eventType
	}
	return out
}

// --- helpers to build a scenario ---

func testScenario(scenarioID, agentID string, steps []StepDef, varSets []map[string]any) ScenarioDTO {
	return ScenarioDTO{
		ScenarioID: scenarioID, AgentID: agentID, Name: "s", Steps: steps, VarSets: varSets,
		EvalConfig: map[string]any{},
	}
}

func newTestEngine(store *fakeEvalStore, exec *fakeStepExecutor, pub *fakeProgressPublisher, judgeClient JudgeClient) *Engine {
	return &Engine{
		store:      store,
		exec:       exec,
		pub:        pub,
		assertions: &AssertionEngine{},
		judge:      NewJudge(judgeClient),
		logger:     testLogger(),
		metrics:    NewMetrics(newRegistry()),
		now:        func() time.Time { return time.Time{} },
		idGen:      func() (string, error) { return "id", nil },
	}
}

// --- tests ---

func TestEngine_Run_CompletesWithPassingStep(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi", Assertions: []Assertion{
			{Type: AssertTextContains, Config: map[string]any{"text": "hello"}},
		}}},
		[]map[string]any{{"x": 1}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 1, TotalSteps: 1})

	exec := &fakeStepExecutor{def: StepOutcome{AIOutput: "hello world", TotalTokens: 10, LatencyMs: 50}}
	pub := &fakeProgressPublisher{}
	eng := newTestEngine(store, exec, pub, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})

	if err := eng.Run(context.Background(), "er-1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if store.runFinalized != RunStatusCompleted {
		t.Fatalf("finalized status = %q, want completed", store.runFinalized)
	}
	if store.finalizeInput.PassedTestCases != 1 {
		t.Fatalf("passed test cases = %d, want 1", store.finalizeInput.PassedTestCases)
	}
	if store.finalizeInput.PassedSteps != 1 {
		t.Fatalf("passed steps = %d, want 1", store.finalizeInput.PassedSteps)
	}
	if store.finalizeInput.TotalTokens != 10 {
		t.Fatalf("total tokens = %d, want 10", store.finalizeInput.TotalTokens)
	}
	// Progress events: started, test_case_started, step_started, step_completed,
	// test_case_completed, completed.
	types := pub.eventTypes()
	if types[0] != ProgressStarted || types[len(types)-1] != ProgressCompleted {
		t.Fatalf("progress event order = %v", types)
	}
}

func TestEngine_Run_FailingAssertionCountsAsFailedStep(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi", Assertions: []Assertion{
			{Type: AssertTextContains, Config: map[string]any{"text": "planet"}},
		}}},
		[]map[string]any{{}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 1, TotalSteps: 1})

	exec := &fakeStepExecutor{def: StepOutcome{AIOutput: "hello world"}}
	pub := &fakeProgressPublisher{}
	eng := newTestEngine(store, exec, pub, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})

	_ = eng.Run(context.Background(), "er-1")
	if store.finalizeInput.PassedSteps != 0 || store.finalizeInput.FailedSteps != 1 {
		t.Fatalf("steps passed=%d failed=%d, want 0/1", store.finalizeInput.PassedSteps, store.finalizeInput.FailedSteps)
	}
	// A test_case whose only step failed → failed test case.
	if store.finalizeInput.PassedTestCases != 0 || store.finalizeInput.FailedTestCases != 1 {
		t.Fatalf("cases passed=%d failed=%d, want 0/1", store.finalizeInput.PassedTestCases, store.finalizeInput.FailedTestCases)
	}
}

func TestEngine_Run_VarSetsExpandToTestCases(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "translate {{text}}", Assertions: []Assertion{
			{Type: AssertTextContains, Config: map[string]any{"text": "ok"}},
		}}},
		[]map[string]any{{"text": "A"}, {"text": "B"}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 2, TotalSteps: 2})

	exec := &fakeStepExecutor{def: StepOutcome{AIOutput: "ok"}}
	pub := &fakeProgressPublisher{}
	eng := newTestEngine(store, exec, pub, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})

	_ = eng.Run(context.Background(), "er-1")
	// 2 test cases → 2 ExecuteStep calls, each with substituted message.
	if len(exec.calls) != 2 {
		t.Fatalf("ExecuteStep calls = %d, want 2", len(exec.calls))
	}
	if got := exec.calls[0].messages[0].Content; got != "translate A" {
		t.Fatalf("first call message = %q, want 'translate A'", got)
	}
	if got := exec.calls[1].messages[0].Content; got != "translate B" {
		t.Fatalf("second call message = %q, want 'translate B'", got)
	}
	if store.finalizeInput.PassedTestCases != 2 {
		t.Fatalf("passed cases = %d, want 2", store.finalizeInput.PassedTestCases)
	}
}

func TestEngine_Run_ThreadIDIncludesEvalPrefixAndIndex(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi"}},
		[]map[string]any{{}, {}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 2, TotalSteps: 2})

	exec := &fakeStepExecutor{}
	eng := newTestEngine(store, exec, &fakeProgressPublisher{}, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})
	_ = eng.Run(context.Background(), "er-1")

	if len(exec.calls) < 2 {
		t.Fatalf("want 2 calls, got %d", len(exec.calls))
	}
	tid0 := exec.calls[0].threadID
	tid1 := exec.calls[1].threadID
	if tid0 == tid1 {
		t.Fatalf("thread ids should differ per test case: %q == %q", tid0, tid1)
	}
	// Both must carry the eval- prefix and the eval run id + index.
	for i, tid := range []string{tid0, tid1} {
		want := fmt.Sprintf("eval-agent-1-er-1-%d", i)
		if tid != want {
			t.Fatalf("thread id %d = %q, want %q", i, tid, want)
		}
	}
}

func TestEngine_Run_CancelMarksCancelled(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi"}},
		[]map[string]any{{}, {}}, // 2 test cases
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 2, TotalSteps: 2})

	exec := &fakeStepExecutor{}
	eng := newTestEngine(store, exec, &fakeProgressPublisher{}, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel after the first test case's first step completes.
	exec.onFirstCall = cancel
	_ = eng.Run(ctx, "er-1")
	if !store.runCancelled {
		t.Fatal("expected run to be marked cancelled")
	}
}

func TestEngine_Run_StepExecutorErrorFailsStep(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi", Assertions: []Assertion{
			{Type: AssertTextContains, Config: map[string]any{"text": "x"}},
		}}},
		[]map[string]any{{}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 1, TotalSteps: 1})

	exec := &fakeStepExecutor{execErr: errors.New("model boom")}
	eng := newTestEngine(store, exec, &fakeProgressPublisher{}, &fakeJudgeClient{resp: `{"score":1,"reason":"x"}`})
	_ = eng.Run(context.Background(), "er-1")
	if store.finalizeInput.ErrorTestCases != 1 {
		t.Fatalf("error test cases = %d, want 1", store.finalizeInput.ErrorTestCases)
	}
}

func TestEngine_Run_LLMJudgeAssertionResolved(t *testing.T) {
	store := newFakeEvalStore()
	store.seedScenario(testScenario("sc-1", "agent-1",
		[]StepDef{{Order: 0, UserMessage: "hi", Assertions: []Assertion{
			{Type: AssertTextContains, Config: map[string]any{"text": "hello"}},
			{Type: AssertLLMJudge, Config: map[string]any{"criteria": "polite", "threshold": 0.7}},
		}}},
		[]map[string]any{{}},
	))
	store.seedRun(EvalRunDTO{EvalRunID: "er-1", ScenarioID: "sc-1", AgentID: "agent-1", Status: RunStatusPending, TotalTestCases: 1, TotalSteps: 1})

	exec := &fakeStepExecutor{def: StepOutcome{AIOutput: "hello there"}}
	eng := newTestEngine(store, exec, &fakeProgressPublisher{}, &fakeJudgeClient{resp: `{"score":0.9,"reason":"polite"}`})
	_ = eng.Run(context.Background(), "er-1")
	// Both assertions pass → step passed.
	if store.finalizeInput.PassedSteps != 1 {
		t.Fatalf("passed steps = %d, want 1 (both assertions pass)", store.finalizeInput.PassedSteps)
	}
}

func TestEngine_Run_RunNotFoundReturnsError(t *testing.T) {
	store := newFakeEvalStore()
	eng := newTestEngine(store, &fakeStepExecutor{}, &fakeProgressPublisher{}, &fakeJudgeClient{})
	if err := eng.Run(context.Background(), "missing"); !errors.Is(err, ErrEvalRunNotFound) {
		t.Fatalf("Run missing = %v, want ErrEvalRunNotFound", err)
	}
}
