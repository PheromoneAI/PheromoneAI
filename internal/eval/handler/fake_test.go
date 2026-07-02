package handler

import (
	"context"
	"sync"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
)

// fakeStore is an in-memory eval.Store for handler tests.
type fakeStore struct {
	mu                  sync.Mutex
	scenarios           map[string]eval.ScenarioDTO
	templates           map[string]eval.TemplateDTO
	runs                map[string]*eval.EvalRunDTO
	results             map[string]*eval.RunResultDTO
	steps               map[string]*eval.StepResultDTO
	shareLinks          map[string]eval.ShareLinkDTO
	templateUsageBumped bool
	shareAccessBumped   bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		scenarios: map[string]eval.ScenarioDTO{}, templates: map[string]eval.TemplateDTO{},
		runs: map[string]*eval.EvalRunDTO{}, results: map[string]*eval.RunResultDTO{},
		steps: map[string]*eval.StepResultDTO{}, shareLinks: map[string]eval.ShareLinkDTO{},
	}
}

func (f *fakeStore) CreateScenario(_ context.Context, in eval.CreateScenarioInput) (eval.ScenarioDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := eval.ScenarioDTO{ScenarioID: in.ScenarioID, AgentID: in.AgentID, Name: in.Name, Description: in.Description, TemplateID: in.TemplateID, EvalConfig: in.EvalConfig, VarSets: in.VarSets, Steps: in.Steps, CreatedBy: in.CreatedBy}
	f.scenarios[in.ScenarioID] = s
	return s, nil
}
func (f *fakeStore) GetScenario(_ context.Context, id string) (eval.ScenarioDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.scenarios[id]
	if !ok {
		return eval.ScenarioDTO{}, eval.ErrScenarioNotFound
	}
	return s, nil
}
func (f *fakeStore) GetScenarioAgentID(ctx context.Context, id string) (string, error) {
	s, err := f.GetScenario(ctx, id)
	if err != nil {
		return "", err
	}
	return s.AgentID, nil
}
func (f *fakeStore) ListScenariosByAgent(_ context.Context, agentID string) ([]eval.ScenarioDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []eval.ScenarioDTO
	for _, s := range f.scenarios {
		if s.AgentID == agentID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeStore) UpdateScenario(_ context.Context, id string, in eval.CreateScenarioInput) (eval.ScenarioDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.scenarios[id]
	if !ok {
		return eval.ScenarioDTO{}, eval.ErrScenarioNotFound
	}
	s.Name = in.Name
	s.Description = in.Description
	s.EvalConfig = in.EvalConfig
	s.VarSets = in.VarSets
	s.Steps = in.Steps
	f.scenarios[id] = s
	return s, nil
}
func (f *fakeStore) DeleteScenario(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.scenarios, id)
	return nil
}
func (f *fakeStore) DuplicateScenario(_ context.Context, newID, agentID, name, createdBy, sourceID string) (eval.ScenarioDTO, error) {
	src, err := f.GetScenario(context.Background(), sourceID)
	if err != nil {
		return eval.ScenarioDTO{}, err
	}
	in := eval.CreateScenarioInput{ScenarioID: newID, AgentID: agentID, Name: name, CreatedBy: createdBy, TemplateID: src.TemplateID, EvalConfig: src.EvalConfig, VarSets: src.VarSets, Steps: src.Steps}
	return f.CreateScenario(context.Background(), in)
}
func (f *fakeStore) ListTemplates(_ context.Context, _, _ string) ([]eval.TemplateDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]eval.TemplateDTO, 0, len(f.templates))
	for _, t := range f.templates {
		out = append(out, t)
	}
	return out, nil
}
func (f *fakeStore) GetTemplate(_ context.Context, id string) (eval.TemplateDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.templates[id]
	if !ok {
		return eval.TemplateDTO{}, eval.ErrTemplateNotFound
	}
	return t, nil
}
func (f *fakeStore) CreateTemplate(_ context.Context, t eval.TemplateDTO) (eval.TemplateDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.templates[t.TemplateID] = t
	return t, nil
}
func (f *fakeStore) IncrementTemplateUsage(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.templateUsageBumped = true
	return nil
}
func (f *fakeStore) DeleteTemplate(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.templates, id)
	return nil
}
func (f *fakeStore) CreateEvalRun(_ context.Context, in eval.CreateEvalRunInput) (eval.EvalRunDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := eval.EvalRunDTO{EvalRunID: in.EvalRunID, ScenarioID: in.ScenarioID, AgentID: in.AgentID, SnapshotConfig: in.SnapshotConfig, Status: eval.RunStatusPending, TotalTestCases: in.TotalTestCases, TotalSteps: in.TotalSteps, CreatedBy: in.CreatedBy, CreatedAt: time.Now()}
	f.runs[in.EvalRunID] = &r
	return r, nil
}
func (f *fakeStore) GetEvalRun(_ context.Context, id string) (eval.EvalRunDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.runs[id]
	if !ok {
		return eval.EvalRunDTO{}, eval.ErrEvalRunNotFound
	}
	return *r, nil
}
func (f *fakeStore) GetEvalRunAgentID(ctx context.Context, id string) (string, error) {
	r, err := f.GetEvalRun(ctx, id)
	if err != nil {
		return "", err
	}
	return r.AgentID, nil
}
func (f *fakeStore) MarkEvalRunRunning(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[id]; ok {
		r.Status = eval.RunStatusRunning
	}
	return nil
}
func (f *fakeStore) MarkEvalRunCancelled(_ context.Context, id, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[id]; ok {
		r.Status = eval.RunStatusCancelled
	}
	return nil
}
func (f *fakeStore) FinalizeEvalRun(_ context.Context, in eval.FinalizeEvalRunInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.runs[in.EvalRunID]; ok {
		r.Status = in.Status
		r.PassedTestCases = in.PassedTestCases
		r.FailedTestCases = in.FailedTestCases
		r.ErrorTestCases = in.ErrorTestCases
		r.TotalTokens = in.TotalTokens
	}
	return nil
}
func (f *fakeStore) ListEvalRunsByAgent(_ context.Context, agentID, _ string, _, _ int32) ([]eval.EvalRunDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []eval.EvalRunDTO
	for _, r := range f.runs {
		if r.AgentID == agentID {
			out = append(out, *r)
		}
	}
	return out, nil
}
func (f *fakeStore) CountEvalRunsByAgent(_ context.Context, agentID, _ string) (int32, error) {
	runs, _ := f.ListEvalRunsByAgent(context.Background(), agentID, "", 0, 0)
	return int32(len(runs)), nil
}
func (f *fakeStore) CreateEvalRunResult(_ context.Context, resultID, evalRunID string, idx int32, vars map[string]any) (eval.RunResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := eval.RunResultDTO{ResultID: resultID, EvalRunID: evalRunID, TestIndex: idx, InputVars: vars, Status: eval.ResultStatusPending}
	f.results[resultID] = &r
	return r, nil
}
func (f *fakeStore) UpdateEvalRunResult(_ context.Context, resultID, status string, total, passed, failed, tokens int32, dur int64, threadID string) error {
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
func (f *fakeStore) GetEvalRunResults(_ context.Context, evalRunID string) ([]eval.RunResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []eval.RunResultDTO
	for _, r := range f.results {
		if r.EvalRunID == evalRunID {
			out = append(out, *r)
		}
	}
	return out, nil
}
func (f *fakeStore) CreateEvalStepResult(_ context.Context, stepResultID, resultID string, order int32, desc, msg string) (eval.StepResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := eval.StepResultDTO{StepResultID: stepResultID, ResultID: resultID, StepOrder: order, StepDescription: desc, UserMessage: msg, Status: eval.ResultStatusPending}
	f.steps[stepResultID] = &s
	return s, nil
}
func (f *fakeStore) UpdateEvalStepResult(_ context.Context, in eval.StepResultDTO) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps[in.StepResultID] = &in
	return nil
}
func (f *fakeStore) GetEvalStepResultsByResult(_ context.Context, resultID string) ([]eval.StepResultDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []eval.StepResultDTO
	for _, s := range f.steps {
		if s.ResultID == resultID {
			out = append(out, *s)
		}
	}
	return out, nil
}
func (f *fakeStore) GetEvalStepResultsByRun(_ context.Context, evalRunID string) ([]eval.StepResultDTO, error) {
	results, _ := f.GetEvalRunResults(context.Background(), evalRunID)
	var out []eval.StepResultDTO
	for _, r := range results {
		ss, _ := f.GetEvalStepResultsByResult(context.Background(), r.ResultID)
		out = append(out, ss...)
	}
	return out, nil
}
func (f *fakeStore) CreateShareLink(_ context.Context, link eval.ShareLinkDTO) (eval.ShareLinkDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shareLinks[link.ShareToken] = link
	return link, nil
}
func (f *fakeStore) GetShareLink(_ context.Context, token string) (eval.ShareLinkDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.shareLinks[token]
	if !ok {
		return eval.ShareLinkDTO{}, eval.ErrShareTokenInvalid
	}
	return l, nil
}
func (f *fakeStore) IncrementShareAccess(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shareAccessBumped = true
	return nil
}

// fakeLauncher records the last LaunchEvalRun call.
type fakeLauncher struct {
	lastAgentID   string
	lastEvalRunID string
	runID         string
	err           error
}

func (l *fakeLauncher) LaunchEvalRun(_ context.Context, agentID, evalRunID, _ string) (string, error) {
	l.lastAgentID = agentID
	l.lastEvalRunID = evalRunID
	if l.err != nil {
		return "", l.err
	}
	if l.runID == "" {
		return "run-trigger-" + evalRunID, nil
	}
	return l.runID, nil
}
