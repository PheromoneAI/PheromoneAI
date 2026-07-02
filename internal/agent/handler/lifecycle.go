package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// publishAgent handles POST /api/agents/{name}/publish. Validates the lifecycle
// transition, requires a non-empty soul and (when set) an enabled model, then
// moves the agent to published. On first publish the credentials hook generates
// the AK/SK + default Bearer Token; the response carries them with
// display_once=true (spec: publish 前置校验 / Agent 状态机非法转移).
//
// The status move and the first-publish credential mint run in ONE transaction
// so a credential failure rolls back the status move (no published-but-no-creds
// intermediate state). The hook receives the tx (spec: OnFirstPublish 事务集成).
func (h *Handler) publishAgent(c *gin.Context) {
	h.runLifecycle(c, agent.ActionPublish, func(row agent.AgentRow) (agent.AgentResponse, error) {
		// publish precondition: soul must be set.
		if row.Soul == "" {
			return agent.AgentResponse{}, agent.ErrSoulRequired
		}
		// publish precondition: when a model is set, it must exist & be enabled.
		if row.ModelName != "" {
			exists, err := h.store.TeamModelExists(c.Request.Context(), row.TeamID, row.ModelName)
			if err != nil {
				return agent.AgentResponse{}, err
			}
			if !exists {
				return agent.AgentResponse{}, agent.ErrModelNotAvailable.WithDetail("model_name", row.ModelName)
			}
		}
		// First-publish credentials minted inside the same tx as the status
		// move. The hook is a noop until add-agent-credentials lands; a noop
		// returns empty values and the response omits the secret fields.
		var sk, bearer string
		err := h.store.RunInTx(c.Request.Context(), func(tx pgx.Tx) error {
			if err := h.store.UpdateStatusTx(c.Request.Context(), tx, row.AgentID, agent.StatusPublished); err != nil {
				return err
			}
			var hookErr error
			sk, bearer, hookErr = h.creds.OnFirstPublish(c.Request.Context(), tx, row.AgentID)
			return hookErr
		})
		if err != nil {
			return agent.AgentResponse{}, err
		}
		resp := toAgentResponse(row)
		resp.Status = agent.StatusPublished
		if sk != "" {
			resp.SecretKey = sk
			resp.DefaultBearerToken = bearer
			resp.DisplayOnce = true
		}
		// Rebuild the A2A Agent Card now that the agent is published (the card
		// is the .well-known payload + the discover_agents catalog source).
		// Best-effort: a failure is WARN'd inside RebuildCard and does not roll
		// back the publish (spec: 失败不阻塞).
		if h.cardRebuild != nil {
			h.cardRebuild.RebuildCard(c.Request.Context(), row.AgentID)
		}
		return resp, nil
	})
}

// disableAgent handles POST /api/agents/{name}/disable.
func (h *Handler) disableAgent(c *gin.Context) {
	h.runLifecycle(c, agent.ActionDisable, func(row agent.AgentRow) (agent.AgentResponse, error) {
		if err := h.store.UpdateStatus(c.Request.Context(), row.AgentID, agent.StatusDisabled); err != nil {
			return agent.AgentResponse{}, err
		}
		resp := toAgentResponse(row)
		resp.Status = agent.StatusDisabled
		return resp, nil
	})
}

// archiveAgent handles POST /api/agents/{name}/archive.
func (h *Handler) archiveAgent(c *gin.Context) {
	h.runLifecycle(c, agent.ActionArchive, func(row agent.AgentRow) (agent.AgentResponse, error) {
		if err := h.store.UpdateStatus(c.Request.Context(), row.AgentID, agent.StatusArchived); err != nil {
			return agent.AgentResponse{}, err
		}
		resp := toAgentResponse(row)
		resp.Status = agent.StatusArchived
		return resp, nil
	})
}

// restoreAgent handles POST /api/agents/{name}/restore. Restores an archived
// agent to draft (the caller must re-publish; there is no archived→published
// shortcut). Soft-deleted restoration is not exposed in v0.1 (design: 暂不实现).
func (h *Handler) restoreAgent(c *gin.Context) {
	h.runLifecycle(c, agent.ActionRestore, func(row agent.AgentRow) (agent.AgentResponse, error) {
		if err := h.store.UpdateStatus(c.Request.Context(), row.AgentID, agent.StatusDraft); err != nil {
			return agent.AgentResponse{}, err
		}
		resp := toAgentResponse(row)
		resp.Status = agent.StatusDraft
		return resp, nil
	})
}

// runLifecycle is the shared lifecycle path: load the agent, validate the
// transition via the state machine, run the action, and respond. An illegal
// transition yields 409 invalid_status_transition with current_status +
// requested_action (spec: Agent 状态机非法转移).
func (h *Handler) runLifecycle(c *gin.Context, action string, fn func(agent.AgentRow) (agent.AgentResponse, error)) {
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	to, err := agent.CanTransition(row.Status, action)
	if err != nil {
		var te *agent.TransitionError
		if errors.As(err, &te) {
			httperr.Respond(c, agent.ErrInvalidStatusTransition.
				WithDetail("current_status", te.CurrentStatus).
				WithDetail("requested_action", te.RequestedAction))
			return
		}
		httperr.Respond(c, err)
		return
	}
	_ = to // the action fn writes the target status explicitly
	resp, err := fn(row)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	// status changes do NOT invalidate the capability cache (spec: status 变更
	// 不触发能力缓存失效); disable/archive still block external API via status.
	respond(c, http.StatusOK, resp)
}
