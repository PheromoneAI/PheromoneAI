package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

type compareRequest struct {
	RunIDA string `json:"run_id_a"`
	RunIDB string `json:"run_id_b"`
}

// compareEvalRuns aggregates the diff between two eval runs and caches the
// result for 10 minutes (comparison_id). The comparison is not persisted — it's
// a one-off view.
func (h *Handler) compareEvalRuns(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req compareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", err.Error()))
		return
	}
	if req.RunIDA == "" || req.RunIDB == "" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", "run_id_a and run_id_b are required"))
		return
	}
	runA, err := h.store.GetEvalRun(c.Request.Context(), req.RunIDA)
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	runB, err := h.store.GetEvalRun(c.Request.Context(), req.RunIDB)
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	// Both runs must belong to the URL agent (RBAC guard).
	if runA.AgentID != agentID || runB.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrEvalRunNotFound))
		return
	}

	summaryA := runToSummary(runA)
	summaryB := runToSummary(runB)
	cases := alignTestCases(c.Request.Context(), h, req.RunIDA, req.RunIDB)

	comp := eval.Compare(summaryA, summaryB, cases)
	h.cache.Put(comp)
	respond(c, http.StatusOK, comp)
}

// getComparison is GET /api/agents/:name/eval/compare/:cid — retrieve a cached
// comparison by id.
func (h *Handler) getComparison(c *gin.Context) {
	if _, ok := h.resolveAgentID(c); !ok {
		return
	}
	comp, ok := h.cache.Get(c.Param("cid"))
	if !ok {
		httperr.Respond(c, httperr.New(http.StatusNotFound, "comparison_not_found", "comparison expired or not found; re-run the comparison"))
		return
	}
	respond(c, http.StatusOK, comp)
}

func runToSummary(r eval.EvalRunDTO) eval.RunSummary {
	total := r.PassedTestCases + r.FailedTestCases + r.ErrorTestCases
	passRate := 0.0
	if total > 0 {
		passRate = float64(r.PassedTestCases) / float64(total)
	}
	stepsTotal := r.PassedSteps + r.FailedSteps
	toolAcc := 0.0
	if stepsTotal > 0 {
		toolAcc = float64(r.PassedSteps) / float64(stepsTotal)
	}
	return eval.RunSummary{
		PassRate:      passRate,
		TotalTokens:   int64(r.TotalTokens),
		DurationMs:    r.TotalDurationMs,
		ToolAccuracy:  toolAcc,
		JudgeScoreAvg: 0, // aggregated from step_results' llm_judge_scores if needed (v0.1: 0)
	}
}

// alignTestCases builds per-test-case diffs by index across two runs. Empty when
// either run has no results.
func alignTestCases(ctx context.Context, h *Handler, runA, runB string) []eval.TestCaseDiff {
	resultsA, _ := h.store.GetEvalRunResults(ctx, runA)
	resultsB, _ := h.store.GetEvalRunResults(ctx, runB)
	maxLen := len(resultsA)
	if len(resultsB) > maxLen {
		maxLen = len(resultsB)
	}
	out := make([]eval.TestCaseDiff, 0, maxLen)
	for i := 0; i < maxLen; i++ {
		diff := eval.TestCaseDiff{TestIndex: i}
		if i < len(resultsA) {
			diff.StatusA = resultsA[i].Status
			diff.TokensA = int64(resultsA[i].TotalTokens)
		}
		if i < len(resultsB) {
			diff.StatusB = resultsB[i].Status
			diff.TokensB = int64(resultsB[i].TotalTokens)
		}
		out = append(out, diff)
	}
	return out
}
