package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// GetRun handles GET /api/v1/agents/:id/runs/:run_id. The Authenticator
// middleware has already verified the credential matches :id, so the run is
// fetched scoped by that agent_id. A miss (unknown run_id OR a run belonging
// to another agent) is 404 run_not_found — no enumeration leak.
func (h *Handler) GetRun(c *gin.Context) {
	agentID := agentID(c)
	runID := c.Param("run_id")

	res, err := h.store.GetRun(c.Request.Context(), agentID, runID)
	if err != nil {
		if errors.Is(err, run.ErrRunNotFound) {
			httperr.Respond(c, run.ErrRunNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, runResponse{RunResult: res})
}

// runResponse wraps run.RunResult so future envelope changes (e.g. a
// top-level field) do not break the wire shape. Today it is a transparent
// passthrough.
type runResponse struct {
	run.RunResult
}
