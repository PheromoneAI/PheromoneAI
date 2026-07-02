package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// exportEvalRun returns the run + results + steps in JSON or CSV.
func (h *Handler) exportEvalRun(c *gin.Context) {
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
	results, _ := h.store.GetEvalRunResults(c.Request.Context(), run.EvalRunID)
	steps, _ := h.store.GetEvalStepResultsByRun(c.Request.Context(), run.EvalRunID)
	format := c.DefaultQuery("format", "json")

	switch format {
	case "csv":
		c.Header("Content-Type", "text/csv")
		c.Header("Content-Disposition", "attachment; filename=eval-"+run.EvalRunID+".csv")
		c.String(http.StatusOK, evalRunToCSV(run, results, steps))
	default:
		respond(c, http.StatusOK, gin.H{"run": run, "results": results, "steps": steps})
	}
}

// reportEvalRun renders a markdown or HTML report.
func (h *Handler) reportEvalRun(c *gin.Context) {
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
	results, _ := h.store.GetEvalRunResults(c.Request.Context(), run.EvalRunID)
	steps, _ := h.store.GetEvalStepResultsByRun(c.Request.Context(), run.EvalRunID)
	format := c.DefaultQuery("format", "markdown")

	switch format {
	case "html":
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, evalRunToHTML(run, results, steps))
	default:
		c.Header("Content-Type", "text/markdown; charset=utf-8")
		c.String(http.StatusOK, evalRunToMarkdown(run, results, steps))
	}
}

func evalRunToCSV(run eval.EvalRunDTO, results []eval.RunResultDTO, steps []eval.StepResultDTO) string {
	var b strings.Builder
	b.WriteString("test_index,step_order,status,passed_assertions,failed_assertions,tokens,latency_ms\n")
	// Index steps by result for ordering.
	stepsByResult := map[string][]eval.StepResultDTO{}
	for _, s := range steps {
		stepsByResult[s.ResultID] = append(stepsByResult[s.ResultID], s)
	}
	for _, r := range results {
		for _, s := range stepsByResult[r.ResultID] {
			passed, failed := countAssertions(s)
			b.WriteString(itoa(int(r.TestIndex)))
			b.WriteString(",")
			b.WriteString(itoa(int(s.StepOrder)))
			b.WriteString(",")
			b.WriteString(s.Status)
			b.WriteString(",")
			b.WriteString(itoa(passed))
			b.WriteString(",")
			b.WriteString(itoa(failed))
			b.WriteString(",")
			b.WriteString(itoa(int(s.TotalTokens)))
			b.WriteString(",")
			b.WriteString(itoa(int(s.LatencyMs)))
			b.WriteString("\n")
		}
	}
	return b.String()
}

func evalRunToMarkdown(run eval.EvalRunDTO, results []eval.RunResultDTO, steps []eval.StepResultDTO) string {
	var b strings.Builder
	b.WriteString("# Eval Run Report\n\n")
	b.WriteString("- **Run ID:** " + run.EvalRunID + "\n")
	b.WriteString("- **Status:** " + run.Status + "\n")
	b.WriteString("- **Pass rate:** " + itoa(int(run.PassedTestCases)) + "/" + itoa(int(run.TotalTestCases)) + " test cases\n")
	b.WriteString("- **Total tokens:** " + itoa(int(run.TotalTokens)) + "\n\n")
	stepsByResult := map[string][]eval.StepResultDTO{}
	for _, s := range steps {
		stepsByResult[s.ResultID] = append(stepsByResult[s.ResultID], s)
	}
	for _, r := range results {
		b.WriteString("## Test Case " + itoa(int(r.TestIndex)) + " (" + r.Status + ")\n\n")
		for _, s := range stepsByResult[r.ResultID] {
			b.WriteString("### Step " + itoa(int(s.StepOrder)) + ": " + s.StepDescription + "\n")
			b.WriteString("- Status: " + s.Status + "\n")
			b.WriteString("- Output: " + truncate(s.AIOutput, 200) + "\n\n")
		}
	}
	return b.String()
}

func evalRunToHTML(run eval.EvalRunDTO, results []eval.RunResultDTO, steps []eval.StepResultDTO) string {
	md := evalRunToMarkdown(run, results, steps)
	return "<!DOCTYPE html><html><head><meta charset='utf-8'><title>Eval Report</title></head><body><pre>" + escapeHTML(md) + "</pre></body></html>"
}

func countAssertions(s eval.StepResultDTO) (passed, failed int) {
	for _, a := range s.AssertionResults {
		switch a.Status {
		case eval.StatusPass:
			passed++
		case eval.StatusFail, eval.StatusError:
			failed++
		}
	}
	return
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func escapeHTML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
