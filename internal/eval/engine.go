package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// Engine is the evaluation execution orchestrator. The Worker calls Run when it
// claims a runs row carrying metadata.eval_run_id (see worker.Runner.Execute
// dispatch). Engine does NOT call worker.Runner — that path is too coupled to
// the runs table (finishRun writes runs.status + PublishEnd + run_events). Instead
// it drives each step through a StepExecutor (eino-backed adapter wired by the
// worker) and writes outcomes to the eval_* tables.
type Engine struct {
	store      Store
	exec       StepExecutor
	pub        ProgressPublisher
	assertions *AssertionEngine
	judge      *Judge
	logger     *slog.Logger
	metrics    *Metrics
	now        func() time.Time
	idGen      func() (string, error)

	mockMCPServers    []MockMCPServer
	parallelTestCases int
}

// EngineOption configures an Engine.
type EngineOption func(*Engine)

// WithMockMCPServers sets the mock MCP /reset URL list (cleared between runs).
func WithMockMCPServers(servers []MockMCPServer) EngineOption {
	return func(e *Engine) { e.mockMCPServers = servers }
}

// WithParallelTestCases sets the per-run test_case concurrency (default 1 = serial).
func WithParallelTestCases(n int) EngineOption {
	return func(e *Engine) {
		if n > 1 {
			e.parallelTestCases = n
		}
	}
}

// NewEngine builds an Engine. The worker injects the real StepExecutor +
// ProgressPublisher + Judge client; tests inject fakes.
func NewEngine(store Store, exec StepExecutor, pub ProgressPublisher, judge *Judge, metrics *Metrics, logger *slog.Logger, opts ...EngineOption) *Engine {
	e := &Engine{
		store:             store,
		exec:              exec,
		pub:               pub,
		assertions:        &AssertionEngine{},
		judge:             judge,
		metrics:           metrics,
		logger:            logger,
		now:               time.Now,
		idGen:             func() (string, error) { return crypto.RandomBase62(12) },
		parallelTestCases: 1,
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// SetNow overrides the clock (tests).
func (e *Engine) SetNow(fn func() time.Time) { e.now = fn }

// SetIDGen overrides the id generator (tests).
func (e *Engine) SetIDGen(fn func() (string, error)) { e.idGen = fn }

// Run executes one eval run end-to-end. It returns nil on completion (success
// or failure of the run itself); the eval_runs row reflects the outcome. A ctx
// cancellation marks the run cancelled and returns nil.
func (e *Engine) Run(ctx context.Context, evalRunID string) error {
	runStart := e.now()

	run, err := e.store.GetEvalRun(ctx, evalRunID)
	if err != nil {
		return err
	}
	scenario, err := e.store.GetScenario(ctx, run.ScenarioID)
	if err != nil {
		// failRun already recorded the failure on the eval_runs row; returning
		// the error would let the Worker mark the trigger run failed too, but the
		// eval-level failure is the meaningful signal, so we swallow it here.
		e.failRun(ctx, evalRunID, "scenario_load_failed: "+err.Error(), runStart)
		return nil //nolint:nilerr // intentional: failure already recorded
	}

	if err := e.store.MarkEvalRunRunning(ctx, evalRunID); err != nil {
		e.logger.Warn("mark_eval_run_running_failed", "eval_run_id", evalRunID, "error", err)
	}

	// Mock MCP reset (best-effort).
	ResetMockMCPServersWithConfig(ctx, e.mockMCPServers, e.logger)

	testCases := ExpandVarSets(scenario.VarSets)
	e.publish(ctx, evalRunID, ProgressStarted, map[string]any{
		"total_test_cases":   len(testCases),
		"estimated_duration": len(testCases) * len(scenario.Steps),
	})

	var (
		passedCases, failedCases, errorCases int32
		passedSteps, failedSteps             int32
		totalTokens                          int32
		totalDuration                        int64
		cancelled                            bool
	)

	for idx, vars := range testCases {
		if err := ctx.Err(); err != nil {
			cancelled = true
			break
		}
		oc := e.executeTestCase(ctx, run, evalRunID, idx, vars, scenario.Steps)
		passedSteps += oc.passedSteps
		failedSteps += oc.failedSteps
		totalTokens += oc.tokens
		totalDuration += oc.duration
		switch oc.status {
		case ResultStatusError:
			errorCases++
		case ResultStatusFailed:
			failedCases++
		default:
			passedCases++
		}
	}

	if cancelled {
		_ = e.store.MarkEvalRunCancelled(ctx, evalRunID, "cancelled by context")
		e.publish(ctx, evalRunID, ProgressError, map[string]any{"message": "cancelled"})
		e.metrics.incRun(run.AgentID, RunStatusCancelled)
		return nil
	}

	e.finalizeRun(ctx, evalRunID, run.AgentID, runStart, finalizeTotals{
		passedCases: passedCases, failedCases: failedCases, errorCases: errorCases,
		passedSteps: passedSteps, failedSteps: failedSteps,
		totalTokens: totalTokens, totalDuration: totalDuration,
		testCaseCount: ClampInt32(len(testCases)),
	})
	return nil
}

// testCaseOutcome is one test_case's contribution to the run aggregates.
type testCaseOutcome struct {
	status      string
	passedSteps int32
	failedSteps int32
	tokens      int32
	duration    int64
}

// executeTestCase runs one test_case: creates its result row, drives the steps,
// updates the result with the aggregated status, and emits progress events.
func (e *Engine) executeTestCase(ctx context.Context, run EvalRunDTO, evalRunID string, idx int, vars map[string]any, steps []StepDef) testCaseOutcome {
	threadID := fmt.Sprintf("eval-%s-%s-%d", run.AgentID, evalRunID, idx)
	e.publish(ctx, evalRunID, ProgressTestCaseStarted, map[string]any{"test_index": idx, "input_vars": vars})

	resultID, _ := e.idGen()
	if _, err := e.store.CreateEvalRunResult(ctx, resultID, evalRunID, ClampInt32(idx), vars); err != nil {
		e.logger.Warn("create_eval_run_result_failed", "eval_run_id", evalRunID, "error", err)
	}

	tcPassed, tcFailed, tcErrored, tcTokens, tcDur := e.runTestCase(ctx, evalRunID, run.AgentID, threadID, resultID, ClampInt32(idx), steps, vars)

	status := ResultStatusPassed
	switch {
	case tcErrored > 0:
		status = ResultStatusError
	case tcFailed > 0:
		status = ResultStatusFailed
	}
	e.metrics.incTestCase(run.AgentID, status)

	if err := e.store.UpdateEvalRunResult(ctx, resultID, status, ClampInt32(len(steps)), tcPassed, tcFailed+tcErrored, tcTokens, tcDur, threadID); err != nil {
		e.logger.Warn("update_eval_run_result_failed", "eval_run_id", evalRunID, "error", err)
	}
	e.publish(ctx, evalRunID, ProgressTestCaseCompleted, map[string]any{
		"test_index": idx, "status": status, "passed_steps": tcPassed, "failed_steps": tcFailed + tcErrored, "tokens": tcTokens,
	})
	return testCaseOutcome{status: status, passedSteps: tcPassed, failedSteps: tcFailed + tcErrored, tokens: tcTokens, duration: tcDur}
}

// finalizeTotals is the aggregated counters passed to FinalizeEvalRun.
type finalizeTotals struct {
	passedCases, failedCases, errorCases int32
	passedSteps, failedSteps             int32
	totalTokens                          int32
	totalDuration                        int64
	testCaseCount                        int32
}

// finalizeRun writes the terminal eval_runs row + completed progress + metrics.
func (e *Engine) finalizeRun(ctx context.Context, evalRunID, agentID string, runStart time.Time, t finalizeTotals) {
	status := RunStatusCompleted
	if t.errorCases > 0 && t.passedCases == 0 && t.failedCases == 0 {
		// Every test case errored (e.g. model down) → run failed, not completed.
		status = RunStatusFailed
	}
	finalize := FinalizeEvalRunInput{
		EvalRunID:       evalRunID,
		Status:          status,
		PassedTestCases: t.passedCases,
		FailedTestCases: t.failedCases,
		ErrorTestCases:  t.errorCases,
		PassedSteps:     t.passedSteps,
		FailedSteps:     t.failedSteps,
		TotalTokens:     t.totalTokens,
		TotalDurationMs: t.totalDuration,
	}
	if t.testCaseCount > 0 {
		finalize.AvgLatencyMs = float64(t.totalDuration) / float64(t.testCaseCount)
	}
	if err := e.store.FinalizeEvalRun(ctx, finalize); err != nil {
		e.logger.Warn("finalize_eval_run_failed", "eval_run_id", evalRunID, "error", err)
	}
	passRate := 0.0
	if t.testCaseCount > 0 {
		passRate = float64(t.passedCases) / float64(t.testCaseCount)
	}
	e.publish(ctx, evalRunID, ProgressCompleted, map[string]any{
		"pass_rate": passRate, "total_tokens": t.totalTokens, "total_duration_ms": t.totalDuration,
	})
	e.metrics.incRun(agentID, status)
	e.metrics.observeRunDuration(agentID, e.now().Sub(runStart).Seconds())
}

// runTestCase executes one test_case's steps sequentially, writing each step's
// outcome + assertion results. Returns step counters + tokens + duration.
func (e *Engine) runTestCase(ctx context.Context, evalRunID, agentID, threadID, resultID string, testIndex int32, steps []StepDef, vars map[string]any) (passed, failed, errored int32, tokens int32, duration int64) {
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return
		}
		e.publish(ctx, evalRunID, ProgressStepStarted, map[string]any{
			"test_index": testIndex, "step_order": step.Order, "description": step.Description,
		})

		stepResultID, _ := e.idGen()
		userMsg := Substitute(step.UserMessage, vars)
		if _, err := e.store.CreateEvalStepResult(ctx, stepResultID, resultID, ClampInt32(step.Order), step.Description, userMsg); err != nil {
			e.logger.Warn("create_eval_step_result_failed", "eval_run_id", evalRunID, "error", err)
		}

		stepStart := e.now()
		outcome, execErr := e.exec.ExecuteStep(ctx, agentID, threadID, []EvalMessage{
			{Role: "user", Content: userMsg},
		})
		latency := e.now().Sub(stepStart).Milliseconds()

		var (
			assertionResults []AssertionResult
			stepStatus       string
			stepErr          string
		)
		switch {
		case execErr != nil:
			stepStatus = ResultStatusError
			stepErr = execErr.Error()
			errored++
		default:
			assertionResults = e.runAssertions(ctx, step.Assertions, outcome, vars, userMsg)
			stepStatus = stepStatusFromAssertions(assertionResults)
			switch stepStatus {
			case ResultStatusPassed:
				passed++
			case ResultStatusFailed:
				failed++
			case ResultStatusError:
				errored++
			}
		}

		judgeScores := judgeScoreMap(assertionResults)
		dto := StepResultDTO{
			StepResultID:     stepResultID,
			ResultID:         resultID,
			StepOrder:        ClampInt32(step.Order),
			StepDescription:  step.Description,
			UserMessage:      userMsg,
			ToolCalls:        outcome.ToolCalls,
			AIOutput:         outcome.AIOutput,
			InputTokens:      outcome.InputTokens,
			OutputTokens:     outcome.OutputTokens,
			TotalTokens:      outcome.TotalTokens,
			LatencyMs:        latency,
			LLMJudgeScores:   judgeScores,
			AssertionResults: assertionResults,
			Status:           stepStatus,
			ErrorMessage:     stepErr,
		}
		if err := e.store.UpdateEvalStepResult(ctx, dto); err != nil {
			e.logger.Warn("update_eval_step_result_failed", "eval_run_id", evalRunID, "error", err)
		}
		tokens += outcome.TotalTokens
		duration += latency

		e.publish(ctx, evalRunID, ProgressStepCompleted, map[string]any{
			"test_index": testIndex, "step_order": step.Order, "status": stepStatus, "tokens": outcome.TotalTokens, "latency_ms": latency,
		})
	}
	return passed, failed, errored, tokens, duration
}

// runAssertions splits an assertion list into deterministic + LLM-judge batches,
// evaluates both (no short-circuit), and merges the results. Deterministic
// assertions run first (cheap); LLM judges run last (slow, expensive).
func (e *Engine) runAssertions(ctx context.Context, assertions []Assertion, sc StepOutcome, vars map[string]any, userMsg string) []AssertionResult {
	var deterministic, llm []Assertion
	for _, a := range assertions {
		// Substitute placeholders inside the assertion config (e.g. {{text}} in
		// an expected string) so var_sets drive assertion expectations too.
		a.Config = substituteConfig(a.Config, vars)
		if IsLLMJudge(a.Type) {
			llm = append(llm, a)
		} else {
			deterministic = append(deterministic, a)
		}
	}

	results := make([]AssertionResult, 0, len(assertions))
	stepCtx := StepContext{
		ToolCalls:  sc.ToolCalls,
		AIOutput:   sc.AIOutput,
		LatencyMs:  sc.LatencyMs,
		TokensUsed: sc.TotalTokens,
	}
	for _, a := range deterministic {
		r := e.assertions.Check(a, stepCtx)
		e.metrics.incAssertion(a.Type, r.Status)
		results = append(results, r)
	}
	if e.judge != nil && len(llm) > 0 {
		jc := JudgeContext{AIOutput: sc.AIOutput, UserMessage: userMsg}
		for _, a := range llm {
			if expected := strConfig(a.Config, "expected"); expected != "" {
				jc.Expected = expected
			}
		}
		judgeResults := e.judge.EvaluateAll(ctx, llm, jc)
		for i, a := range llm {
			e.metrics.incAssertion(a.Type, judgeResults[i].Status)
		}
		results = append(results, judgeResults...)
	}
	return results
}

// stepStatusFromAssertions derives a step's status from its assertion results:
// any error → error; any fail → failed; otherwise passed.
func stepStatusFromAssertions(results []AssertionResult) string {
	hasFail, hasErr := false, false
	for _, r := range results {
		switch r.Status {
		case StatusError:
			hasErr = true
		case StatusFail:
			hasFail = true
		}
	}
	switch {
	case hasErr:
		return ResultStatusError
	case hasFail:
		return ResultStatusFailed
	default:
		return ResultStatusPassed
	}
}

// judgeScoreMap collects LLM-judge scores into the dimension→score map stored
// on the step result (llm_judge_scores JSONB).
func judgeScoreMap(results []AssertionResult) map[string]float64 {
	m := map[string]float64{}
	for _, r := range results {
		if IsLLMJudge(r.Type) {
			m[r.Type] = r.Score
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// substituteConfig recursively substitutes {{var}} inside an assertion config.
func substituteConfig(config map[string]any, vars map[string]any) map[string]any {
	if config == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range config {
		out[k] = SubstituteValue(v, vars)
	}
	return out
}

// failRun writes a failed terminal state when the run can't even start (e.g.
// scenario missing).
func (e *Engine) failRun(ctx context.Context, evalRunID, reason string, start time.Time) {
	_ = e.store.FinalizeEvalRun(ctx, FinalizeEvalRunInput{
		EvalRunID:       evalRunID,
		Status:          RunStatusFailed,
		ErrorMessage:    reason,
		TotalDurationMs: e.now().Sub(start).Milliseconds(),
	})
	e.publish(ctx, evalRunID, ProgressError, map[string]any{"message": reason})
}

// publish marshals + emits a progress event. Publish failures are logged but
// never abort the run (progress is best-effort; results land in the DB).
func (e *Engine) publish(ctx context.Context, evalRunID, eventType string, payload map[string]any) {
	if e.pub == nil {
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if err := e.pub.PublishProgress(ctx, evalRunID, eventType, data); err != nil {
		e.logger.Warn("eval_progress_publish_failed", "eval_run_id", evalRunID, "event", eventType, "error", err)
	}
}
