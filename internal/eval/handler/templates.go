package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

const templateIDRandomBytes = 6

type templateRequest struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Category     string         `json:"category"`
	ScenarioJSON map[string]any `json:"scenario_json"`
}

func (h *Handler) listTemplates(c *gin.Context) {
	category := c.Query("category")
	templates, err := h.store.ListTemplates(c.Request.Context(), h.userID(c), category)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, gin.H{"items": templates})
}

func (h *Handler) createTemplate(c *gin.Context) {
	var req templateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_body", err.Error()))
		return
	}
	if req.Name == "" || req.Category == "" {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_template", "name and category are required"))
		return
	}
	id, err := newTemplateID()
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	t := eval.TemplateDTO{
		TemplateID:   id,
		Name:         req.Name,
		Description:  req.Description,
		Category:     req.Category,
		Source:       "user",
		CreatedBy:    h.userID(c),
		ScenarioJSON: req.ScenarioJSON,
	}
	created, err := h.store.CreateTemplate(c.Request.Context(), t)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, created)
}

// useTemplate copies a template's scenario_json into a new eval_scenarios row on
// the target agent. The :tid is the template; the body carries the target agent
// (by name in the URL :name) + an optional new scenario name.
func (h *Handler) useTemplate(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	tpl, err := h.store.GetTemplate(c.Request.Context(), c.Param("tid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&body)
	name := body.Name
	if name == "" {
		name = tpl.Name
	}
	// Reconstruct the scenario definition from the template's scenario_json.
	in, err := templateToScenarioInput(tpl, agentID, h.userID(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	scenarioID, err := newScenarioID()
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	in.ScenarioID = scenarioID
	in.Name = name
	in.TemplateID = tpl.TemplateID
	created, err := h.store.CreateScenario(c.Request.Context(), in)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	_ = h.store.IncrementTemplateUsage(c.Request.Context(), tpl.TemplateID)
	respond(c, http.StatusCreated, created)
}

// templateToScenarioInput rebuilds a CreateScenarioInput from a template's
// scenario_json (which carries steps + var_sets + eval_config).
func templateToScenarioInput(tpl eval.TemplateDTO, agentID, createdBy string) (eval.CreateScenarioInput, error) {
	in := eval.CreateScenarioInput{AgentID: agentID, CreatedBy: createdBy}
	if tpl.ScenarioJSON == nil {
		return in, httperr.New(http.StatusBadRequest, "invalid_template", "template scenario_json is empty")
	}
	if v, ok := tpl.ScenarioJSON["var_sets"].([]any); ok {
		in.VarSets = anySliceToMapSlice(v)
	}
	if v, ok := tpl.ScenarioJSON["eval_config"].(map[string]any); ok {
		in.EvalConfig = v
	}
	if v, ok := tpl.ScenarioJSON["steps"].([]any); ok {
		for _, raw := range v {
			m, _ := raw.(map[string]any)
			step := eval.StepDef{}
			if o, ok := m["order"].(float64); ok {
				step.Order = int(o)
			}
			if s, ok := m["description"].(string); ok {
				step.Description = s
			}
			if s, ok := m["user_message"].(string); ok {
				step.UserMessage = s
			}
			if arr, ok := m["assertions"].([]any); ok {
				for _, a := range arr {
					am, _ := a.(map[string]any)
					typ, _ := am["type"].(string)
					cfg, _ := am["config"].(map[string]any)
					step.Assertions = append(step.Assertions, eval.Assertion{Type: typ, Config: cfg})
				}
			}
			in.Steps = append(in.Steps, step)
		}
	}
	if len(in.Steps) == 0 {
		return in, httperr.New(http.StatusBadRequest, "invalid_template", "template has no steps")
	}
	return in, nil
}

func anySliceToMapSlice(v []any) []map[string]any {
	out := make([]map[string]any, 0, len(v))
	for _, e := range v {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func newTemplateID() (string, error) {
	b, err := crypto.RandomBase62(templateIDRandomBytes)
	if err != nil {
		return "", err
	}
	return "tpl-" + b, nil
}
