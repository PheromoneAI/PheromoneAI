//go:build integration

package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newEvalPool builds a migrated pgxpool for eval integration tests.
func newEvalPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbtest.SkipWithoutDocker(t)
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	pool, err := pgxpool.New(ctx, h.ConnString)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// seedAgentForEval inserts the minimal team + agent rows the eval FKs require
// (eval_scenarios.agent_id → agents; eval_runs.agent_id → agents) and returns
// the agent_id.
func seedAgentForEval(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	q := gen.New(pool)
	ctx := context.Background()
	teamID := "team-eval-1"
	agentID := "agent-eval-1"
	if _, err := pool.Exec(ctx, `INSERT INTO users (user_id, is_platform_admin) VALUES ($1, false) ON CONFLICT DO NOTHING`, "u-eval"); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (team_id, name, created_by) VALUES ($1, 't', 'u-eval') ON CONFLICT DO NOTHING`, teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	if _, err := q.CreateAgent(ctx, gen.CreateAgentParams{
		AgentID: agentID, Name: "eval-agent", Status: "published", TeamID: teamID,
		Visibility: "private", CreatedBy: "u-eval", ExtraConfig: []byte("{}"),
		ReasoningEffort: "medium",
	}); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	return agentID
}

// TestEvalStore_ScenarioCRUD exercises scenario create/get/list/update/delete +
// duplicate against real PG, verifying JSONB (steps/var_sets/eval_config) round-trips.
func TestEvalStore_ScenarioCRUD(t *testing.T) {
	pool := newEvalPool(t)
	store := pg.NewEvalStore(pool)
	agentID := seedAgentForEval(t, pool)
	ctx := context.Background()

	in := eval.CreateScenarioInput{
		ScenarioID: "scn-1", AgentID: agentID, Name: "翻译", Description: "d",
		EvalConfig: map[string]any{"judge_model_id": "tm-1"},
		VarSets:    []map[string]any{{"text": "Hello"}, {"text": "World"}},
		Steps: []eval.StepDef{{
			Order: 0, UserMessage: "翻译: {{text}}",
			Assertions: []eval.Assertion{
				{Type: eval.AssertTextContains, Config: map[string]any{"text": "你好"}},
				{Type: eval.AssertLLMJudge, Config: map[string]any{"criteria": "准确", "threshold": 0.7}},
			},
		}},
		CreatedBy: "u-eval",
	}
	created, err := store.CreateScenario(ctx, in)
	if err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	if created.AgentID != agentID || len(created.Steps) != 1 || len(created.VarSets) != 2 {
		t.Fatalf("created = %+v", created)
	}
	if created.Steps[0].Assertions[1].Config["threshold"] != 0.7 {
		t.Fatalf("assertion config JSONB round-trip failed: %+v", created.Steps[0].Assertions[1])
	}

	// Get.
	got, err := store.GetScenario(ctx, "scn-1")
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	if got.Name != "翻译" {
		t.Fatalf("name = %q", got.Name)
	}

	// List.
	list, err := store.ListScenariosByAgent(ctx, agentID)
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v (err %v)", list, err)
	}

	// Update.
	in.Name = "翻译v2"
	updated, err := store.UpdateScenario(ctx, "scn-1", in)
	if err != nil || updated.Name != "翻译v2" {
		t.Fatalf("Update: %v %+v", err, updated)
	}

	// Duplicate.
	dup, err := store.DuplicateScenario(ctx, "scn-2", agentID, "翻译 (copy)", "u-eval", "scn-1")
	if err != nil || dup.ScenarioID != "scn-2" || len(dup.Steps) != 1 {
		t.Fatalf("Duplicate: %v %+v", err, dup)
	}

	// Delete (soft) → Get returns not found.
	if err := store.DeleteScenario(ctx, "scn-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.GetScenario(ctx, "scn-1"); err == nil {
		t.Fatal("GetScenario after delete should fail")
	}
}

// TestEvalStore_EvalRunLifecycle exercises eval_run creation → result/step
// placeholders → updates → finalize, verifying the 0006 status enums + the 0012
// error_message column + JSONB assertion_results round-trip.
func TestEvalStore_EvalRunLifecycle(t *testing.T) {
	pool := newEvalPool(t)
	store := pg.NewEvalStore(pool)
	agentID := seedAgentForEval(t, pool)
	ctx := context.Background()

	// Seed a scenario for the FK.
	sc, err := store.CreateScenario(ctx, eval.CreateScenarioInput{
		ScenarioID: "scn-l", AgentID: agentID, Name: "s", CreatedBy: "u-eval",
		Steps: []eval.StepDef{{Order: 0, UserMessage: "hi"}},
	})
	if err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}

	run, err := store.CreateEvalRun(ctx, eval.CreateEvalRunInput{
		EvalRunID: "er-l", ScenarioID: sc.ScenarioID, AgentID: agentID,
		SnapshotConfig: map[string]any{"k": "v"}, TotalTestCases: 1, TotalSteps: 1, CreatedBy: "u-eval",
	})
	if err != nil {
		t.Fatalf("CreateEvalRun: %v", err)
	}
	if run.Status != eval.RunStatusPending {
		t.Fatalf("status = %q, want pending", run.Status)
	}

	// Mark running.
	if err := store.MarkEvalRunRunning(ctx, "er-l"); err != nil {
		t.Fatalf("MarkRunning: %v", err)
	}
	run, _ = store.GetEvalRun(ctx, "er-l")
	if run.Status != eval.RunStatusRunning {
		t.Fatalf("status = %q, want running", run.Status)
	}

	// Create result + step placeholders.
	_, err = store.CreateEvalRunResult(ctx, "res-l", "er-l", 0, map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("CreateEvalRunResult: %v", err)
	}
	_, err = store.CreateEvalStepResult(ctx, "stp-l", "res-l", 0, "step0", "hi")
	if err != nil {
		t.Fatalf("CreateEvalStepResult: %v", err)
	}

	// Update step result with assertion outcomes (JSONB round-trip).
	err = store.UpdateEvalStepResult(ctx, eval.StepResultDTO{
		StepResultID: "stp-l", ResultID: "res-l", StepOrder: 0, Status: eval.ResultStatusPassed,
		AIOutput: "hello", TotalTokens: 10, LatencyMs: 50,
		AssertionResults: []eval.AssertionResult{
			{Type: eval.AssertTextContains, Status: eval.StatusPass, Expected: "hello", Actual: "hello"},
		},
		LLMJudgeScores: map[string]float64{eval.AssertLLMJudge: 0.9},
	})
	if err != nil {
		t.Fatalf("UpdateEvalStepResult: %v", err)
	}

	steps, err := store.GetEvalStepResultsByRun(ctx, "er-l")
	if err != nil || len(steps) != 1 {
		t.Fatalf("GetStepResultsByRun: %v (len %d)", err, len(steps))
	}
	if steps[0].AssertionResults[0].Status != eval.StatusPass {
		t.Fatalf("assertion JSONB round-trip: %+v", steps[0].AssertionResults)
	}
	if steps[0].LLMJudgeScores[eval.AssertLLMJudge] != 0.9 {
		t.Fatalf("judge scores JSONB round-trip: %+v", steps[0].LLMJudgeScores)
	}

	// Update result + finalize.
	if err := store.UpdateEvalRunResult(ctx, "res-l", eval.ResultStatusPassed, 1, 1, 0, 10, 50, "eval-thread-1"); err != nil {
		t.Fatalf("UpdateEvalRunResult: %v", err)
	}
	if err := store.FinalizeEvalRun(ctx, eval.FinalizeEvalRunInput{
		EvalRunID: "er-l", Status: eval.RunStatusCompleted,
		PassedTestCases: 1, PassedSteps: 1, TotalTokens: 10, TotalDurationMs: 50,
	}); err != nil {
		t.Fatalf("FinalizeEvalRun: %v", err)
	}
	run, _ = store.GetEvalRun(ctx, "er-l")
	if run.Status != eval.RunStatusCompleted {
		t.Fatalf("status = %q, want completed", run.Status)
	}

	// Verify the 0012 error_message column: a fresh run failed while running
	// writes error_message (WHERE status='running' must match).
	store.CreateEvalRun(ctx, eval.CreateEvalRunInput{EvalRunID: "er-fail", ScenarioID: sc.ScenarioID, AgentID: agentID, CreatedBy: "u-eval"})
	store.MarkEvalRunRunning(ctx, "er-fail")
	if err := store.FinalizeEvalRun(ctx, eval.FinalizeEvalRunInput{
		EvalRunID: "er-fail", Status: eval.RunStatusFailed, ErrorMessage: "model down",
	}); err != nil {
		t.Fatalf("FinalizeEvalRun failed: %v", err)
	}
	failed, _ := store.GetEvalRun(ctx, "er-fail")
	if failed.ErrorMessage != "model down" {
		t.Fatalf("error_message = %q, want 'model down' (0012 column)", failed.ErrorMessage)
	}
}

// TestEvalStore_ShareLink exercises share link creation + retrieval + the
// password hash + expiry column.
func TestEvalStore_ShareLink(t *testing.T) {
	pool := newEvalPool(t)
	store := pg.NewEvalStore(pool)
	agentID := seedAgentForEval(t, pool)
	ctx := context.Background()
	sc, _ := store.CreateScenario(ctx, eval.CreateScenarioInput{ScenarioID: "scn-s", AgentID: agentID, Name: "s", CreatedBy: "u-eval", Steps: []eval.StepDef{{Order: 0, UserMessage: "x"}}})
	store.CreateEvalRun(ctx, eval.CreateEvalRunInput{EvalRunID: "er-s", ScenarioID: sc.ScenarioID, AgentID: agentID, CreatedBy: "u-eval"})

	link := eval.ShareLinkDTO{
		ShareToken: "tok-1", EvalRunID: "er-s", CreatedBy: "u-eval",
		ExpiresAt: time.Now().Add(30 * 24 * time.Hour), RequirePassword: true, PasswordHash: "bcrypt-hash",
	}
	if _, err := store.CreateShareLink(ctx, link); err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	got, err := store.GetShareLink(ctx, "tok-1")
	if err != nil || got.PasswordHash != "bcrypt-hash" || !got.RequirePassword {
		t.Fatalf("GetShareLink: %v %+v", err, got)
	}
	if _, err := store.GetShareLink(ctx, "missing"); err == nil {
		t.Fatal("missing token should error")
	}
}
