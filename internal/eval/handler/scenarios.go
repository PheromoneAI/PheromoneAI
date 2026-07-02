package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// scenarioIDRandomBytes → "scn-<base62>" scenario id.
const scenarioIDRandomBytes = 6

type scenarioRequest struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	VarSets     []map[string]any `json:"var_sets"`
	Steps       []eval.StepDef   `json:"steps"`
	EvalConfig  map[string]any   `json:"eval_config"`
}

func (r *scenarioRequest) validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return httperr.New(http.StatusBadRequest, "invalid_scenario_name", "name is required")
	}
	if len(r.Steps) == 0 {
		return httperr.New(http.StatusBadRequest, "invalid_var_sets", "at least one step is required")
	}
	for si, step := range r.Steps {
		for ai, a := range step.Assertions {
			if !eval.ValidAssertionTypes[a.Type] {
				return httperr.New(http.StatusBadRequest, "invalid_assertion_type",
					"step "+itoa(si)+" assertion "+itoa(ai)+" has unknown type "+a.Type)
			}
		}
	}
	return nil
}

func (r *scenarioRequest) toInput(scenarioID, agentID, createdBy, templateID string) eval.CreateScenarioInput {
	return eval.CreateScenarioInput{
		ScenarioID:  scenarioID,
		AgentID:     agentID,
		Name:        r.Name,
		Description: r.Description,
		TemplateID:  templateID,
		EvalConfig:  r.EvalConfig,
		VarSets:     r.VarSets,
		Steps:       r.Steps,
		CreatedBy:   createdBy,
	}
}

func (h *Handler) listScenarios(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	scenarios, err := h.store.ListScenariosByAgent(c.Request.Context(), agentID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, gin.H{"items": scenarios})
}

func (h *Handler) createScenario(c *gin.Context) {
	h.createOrUpdateScenario(c, "", false)
}

func (h *Handler) updateScenario(c *gin.Context) {
	h.createOrUpdateScenario(c, c.Param("sid"), true)
}

func (h *Handler) createOrUpdateScenario(c *gin.Context, scenarioID string, isUpdate bool) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req scenarioRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", err.Error()))
		return
	}
	if err := req.validate(); err != nil {
		httperr.Respond(c, err)
		return
	}
	if isUpdate {
		// Verify ownership: scenario must belong to this agent.
		if _, err := h.store.GetScenario(c.Request.Context(), scenarioID); err != nil {
			httperr.Respond(c, evalErrToHTTP(err))
			return
		}
		updated, err := h.store.UpdateScenario(c.Request.Context(), scenarioID, req.toInput(scenarioID, agentID, h.userID(c), ""))
		if err != nil {
			httperr.Respond(c, evalErrToHTTP(err))
			return
		}
		respond(c, http.StatusOK, updated)
		return
	}
	if scenarioID == "" {
		var err error
		scenarioID, err = newScenarioID()
		if err != nil {
			httperr.Respond(c, err)
			return
		}
	}
	created, err := h.store.CreateScenario(c.Request.Context(), req.toInput(scenarioID, agentID, h.userID(c), ""))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, created)
}

func (h *Handler) getScenario(c *gin.Context) {
	sc, err := h.store.GetScenario(c.Request.Context(), c.Param("sid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	if _, ok := h.resolveAgentID(c); !ok {
		return
	}
	// Cross-agent read guard: scenario's agent must match the URL agent.
	if !h.scenarioBelongsToAgent(c, sc) {
		httperr.Respond(c, evalErrToHTTP(eval.ErrScenarioNotFound))
		return
	}
	respond(c, http.StatusOK, sc)
}

func (h *Handler) deleteScenario(c *gin.Context) {
	sc, err := h.store.GetScenario(c.Request.Context(), c.Param("sid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	if !h.scenarioBelongsToAgent(c, sc) {
		httperr.Respond(c, evalErrToHTTP(eval.ErrScenarioNotFound))
		return
	}
	if err := h.store.DeleteScenario(c.Request.Context(), sc.ScenarioID); err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusNoContent, nil)
}

func (h *Handler) duplicateScenario(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	src, err := h.store.GetScenario(c.Request.Context(), c.Param("sid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	if !h.scenarioBelongsToAgent(c, src) {
		httperr.Respond(c, evalErrToHTTP(eval.ErrScenarioNotFound))
		return
	}
	newID, err := newScenarioID()
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	dup, err := h.store.DuplicateScenario(c.Request.Context(), newID, agentID, src.Name+" (copy)", h.userID(c), src.ScenarioID)
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	respond(c, http.StatusCreated, dup)
}

// scenarioBelongsToAgent resolves the URL :name and checks the scenario's agent.
func (h *Handler) scenarioBelongsToAgent(c *gin.Context, sc eval.ScenarioDTO) bool {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return false
	}
	return sc.AgentID == agentID
}

func newScenarioID() (string, error) {
	b, err := crypto.RandomBase62(scenarioIDRandomBytes)
	if err != nil {
		return "", err
	}
	return "scn-" + b, nil
}

// itoa avoids importing strconv just for error messages.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
