package handler

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// RunLauncher writes the trigger runs row that the Worker claims and dispatches
// to eval.Engine. Defined here (consumer) so the handler doesn't import
// internal/agent/run; cmd/admin wires a run.Creator-backed adapter.
type RunLauncher interface {
	// LaunchEvalRun inserts a pending runs row carrying metadata.eval_run_id for
	// the given agent + eval run, and returns the run_id.
	LaunchEvalRun(ctx context.Context, agentID, evalRunID, createdBy string) (runID string, err error)
}

const evalRunIDRandomBytes = 8

// startEvalRun creates the eval_run + placeholder results/steps + the trigger
// runs row, then returns the eval_run_id. The Worker picks up the trigger run
// and dispatches to eval.Engine.
func (h *Handler) startEvalRun(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	sc, err := h.store.GetScenario(c.Request.Context(), c.Param("sid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	if sc.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrScenarioNotFound))
		return
	}

	testCases := eval.ExpandVarSets(sc.VarSets)
	totalSteps := eval.ClampInt32(len(sc.Steps)) * eval.ClampInt32(len(testCases))

	evalRunID, err := newEvalRunID()
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	// Snapshot the scenario config so the eval is reproducible.
	snapshot := map[string]any{
		"scenario_id": sc.ScenarioID,
		"name":        sc.Name,
		"steps":       sc.Steps,
		"var_sets":    sc.VarSets,
		"eval_config": sc.EvalConfig,
	}
	if _, err := h.store.CreateEvalRun(c.Request.Context(), eval.CreateEvalRunInput{
		EvalRunID:      evalRunID,
		ScenarioID:     sc.ScenarioID,
		AgentID:        agentID,
		SnapshotConfig: snapshot,
		TotalTestCases: eval.ClampInt32(len(testCases)),
		TotalSteps:     totalSteps,
		CreatedBy:      h.userID(c),
	}); err != nil {
		httperr.Respond(c, err)
		return
	}

	// Create placeholder result + step rows so the Engine can UPDATE them in place.
	for idx, vars := range testCases {
		resultID, err := newEvalID("res-")
		if err != nil {
			httperr.Respond(c, err)
			return
		}
		if _, err := h.store.CreateEvalRunResult(c.Request.Context(), resultID, evalRunID, int32(idx), vars); err != nil {
			httperr.Respond(c, err)
			return
		}
		for si, step := range sc.Steps {
			stepID, err := newEvalID("stp-")
			if err != nil {
				httperr.Respond(c, err)
				return
			}
			if _, err := h.store.CreateEvalStepResult(c.Request.Context(), stepID, resultID, int32(si), step.Description, step.UserMessage); err != nil {
				httperr.Respond(c, err)
				return
			}
		}
	}

	// Launch the trigger run (metadata.eval_run_id → Worker dispatches to Engine).
	if h.launcher != nil {
		if _, err := h.launcher.LaunchEvalRun(c.Request.Context(), agentID, evalRunID, h.userID(c)); err != nil {
			httperr.Respond(c, err)
			return
		}
	}

	respond(c, http.StatusCreated, gin.H{"eval_run_id": evalRunID})
}

func (h *Handler) listEvalRuns(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	status := c.Query("status")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	limit := eval.ClampInt32(pageSize)
	offset := eval.ClampInt32((page - 1) * pageSize)
	runs, err := h.store.ListEvalRunsByAgent(c.Request.Context(), agentID, status, limit, offset)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	total, err := h.store.CountEvalRunsByAgent(c.Request.Context(), agentID, status)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, gin.H{"items": runs, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) getEvalRun(c *gin.Context) {
	run, err := h.store.GetEvalRun(c.Request.Context(), c.Param("rid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	if run.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrEvalRunNotFound))
		return
	}
	results, err := h.store.GetEvalRunResults(c.Request.Context(), run.EvalRunID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	// Reshape: include steps inside each result for the detail view.
	type resultWithSteps struct {
		eval.RunResultDTO
		Steps []eval.StepResultDTO `json:"steps"`
	}
	out := make([]resultWithSteps, len(results))
	for i, r := range results {
		steps, _ := h.store.GetEvalStepResultsByResult(c.Request.Context(), r.ResultID)
		out[i] = resultWithSteps{RunResultDTO: r, Steps: steps}
	}
	respond(c, http.StatusOK, gin.H{"run": run, "results": out})
}

// cancelEvalRun marks the eval run cancelled. The Engine checks ctx between
// test_cases and stops. v0.1: a best-effort status flip; the Worker's cancel
// channel (cancel mechanism) is not wired to eval runs in this change.
func (h *Handler) cancelEvalRun(c *gin.Context) {
	run, err := h.store.GetEvalRun(c.Request.Context(), c.Param("rid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	if run.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrEvalRunNotFound))
		return
	}
	if run.Status == eval.RunStatusCompleted || run.Status == eval.RunStatusFailed || run.Status == eval.RunStatusCancelled {
		httperr.Respond(c, httperr.New(http.StatusConflict, "eval_run_already_terminated", "eval run is already in a terminal state"))
		return
	}
	if err := h.store.MarkEvalRunCancelled(c.Request.Context(), run.EvalRunID, "cancelled by user"); err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusAccepted, gin.H{"eval_run_id": run.EvalRunID, "status": eval.RunStatusCancelled})
}

func newEvalRunID() (string, error) { return newEvalID("er-") }

func newEvalID(prefix string) (string, error) {
	b, err := crypto.RandomBase62(evalRunIDRandomBytes)
	if err != nil {
		return "", err
	}
	return prefix + b, nil
}
