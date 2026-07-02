package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// duplicateAgent handles POST /api/agents/{name}/duplicate. Clones the agent +
// skill/mcp links in one transaction; the copy is draft + private with the
// operator as its sole admin. Cross-team duplicate (target_team_id ≠ source
// team) yields 501 (v0.1) (spec: 复制 Handler 关联表).
func (h *Handler) duplicateAgent(c *gin.Context) {
	var req agent.DuplicateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, agent.ErrInvalidRequestBody)
		return
	}
	if err := agent.ValidateName(req.NewName); err != nil {
		httperr.Respond(c, err)
		return
	}
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	// Cross-team duplicate is not supported in v0.1 (the interface is reserved
	// for a same-name future extension).
	if req.TargetTeamID != "" && req.TargetTeamID != row.TeamID {
		httperr.Respond(c, agent.ErrCrossTeamDuplicateNotSupported)
		return
	}

	// Retry once on a PK collision; a name clash maps to 409 agent_name_taken.
	var dup agent.AgentRow
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		id, idErr := h.idGen()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate agent id"))
			return
		}
		dup, err = h.store.Duplicate(c.Request.Context(), agent.DuplicateParams{
			SourceAgentID: row.AgentID,
			NewAgentID:    agent.AgentIDPrefix + id,
			NewName:       req.NewName,
			OperatorID:    h.userID(c),
		})
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			if existing, lookupErr := h.store.GetAgentByTeamAndName(c.Request.Context(), row.TeamID, req.NewName); lookupErr == nil && existing.AgentID != "" {
				httperr.Respond(c, agent.ErrAgentNameTaken)
				return
			}
			continue
		}
		if isUniqueViolation(err) {
			httperr.Respond(c, agent.ErrAgentNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	// Carry the team_name on the response (Duplicate returns "" via the gen row;
	// re-fetch would cost a round-trip — the source's team_name is the same).
	dup.TeamName = row.TeamName
	respond(c, http.StatusCreated, toAgentResponse(dup))
}
