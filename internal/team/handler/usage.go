package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// usageAgentResponse is one agent's slice of the team usage response. Field
// order matches the spec (agent_id, name, calls, total_tokens, rpm_current,
// quota_limit); agents are pre-sorted by calls descending by the store.
type usageAgentResponse struct {
	AgentID     string `json:"agent_id"`
	Name        string `json:"name"`
	Calls       int64  `json:"calls"`
	TotalTokens int64  `json:"total_tokens"`
	RPMCurrent  int64  `json:"rpm_current"`
	QuotaLimit  int64  `json:"quota_limit"`
}

// usageTrendPointResponse is one day of the team usage trend.
type usageTrendPointResponse struct {
	Date        string `json:"date"`
	Calls       int64  `json:"calls"`
	TotalTokens int64  `json:"total_tokens"`
}

// usageResponse is the GET /api/teams/:tid/usage wire shape (spec: team-rbac
// Team 用量端点). window_days defaults to 30; an empty team yields zero totals
// and empty slices (not 404).
type usageResponse struct {
	TotalCalls  int64                     `json:"total_calls"`
	TotalTokens int64                     `json:"total_tokens"`
	WindowDays  int                       `json:"window_days"`
	Agents      []usageAgentResponse      `json:"agents"`
	Trend       []usageTrendPointResponse `json:"trend"`
}

// getTeamUsage returns the aggregated usage of every active agent under the
// team. The rbac guard (RequireTeamRole member+) has already authorized the
// caller; an empty team (no active agents) returns 200 with zero totals.
//
// Query params:
//
//	days — lookback window in days, default 30, clamped to [1, 90].
func (h *Handler) getTeamUsage(c *gin.Context) {
	if h.usageStore == nil {
		// Route is registered only when usageStore is wired, so this is a
		// defensive guard against a misconfiguration rather than a user error.
		httperr.Respond(c, httperr.New(http.StatusServiceUnavailable, "usage_unavailable", "team usage aggregation is not enabled"))
		return
	}
	days := 30
	if s := c.Query("days"); s != "" {
		if d, err := strconv.Atoi(s); err == nil {
			days = d
		}
	}
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}

	usage, err := h.usageStore.GetTeamUsage(c.Request.Context(), h.tid(c), days)
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	now := h.nowFunc()
	agents := make([]usageAgentResponse, 0, len(usage.Agents))
	for _, a := range usage.Agents {
		rpm := int64(0)
		if h.counter != nil {
			if v, rpmErr := h.counter.RPMCurrent(c.Request.Context(), a.AgentID, now); rpmErr == nil {
				rpm = v
			}
		}
		agents = append(agents, usageAgentResponse{
			AgentID:     a.AgentID,
			Name:        a.Name,
			Calls:       a.Calls,
			TotalTokens: a.TotalTokens,
			RPMCurrent:  rpm,
			QuotaLimit:  a.QuotaLimit,
		})
	}

	trend := make([]usageTrendPointResponse, 0, len(usage.Trend))
	for _, p := range usage.Trend {
		trend = append(trend, usageTrendPointResponse{
			Date:        p.Date.UTC().Format(time.DateOnly),
			Calls:       p.Calls,
			TotalTokens: p.TotalTokens,
		})
	}

	c.JSON(http.StatusOK, usageResponse{
		TotalCalls:  usage.TotalCalls,
		TotalTokens: usage.TotalTokens,
		WindowDays:  usage.WindowDays,
		Agents:      agents,
		Trend:       trend,
	})
}
