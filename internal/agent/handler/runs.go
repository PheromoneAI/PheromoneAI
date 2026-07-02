package handler

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// runs.go implements the admin-side run history endpoints for the LogsTab
// (add-web-agent-detail-tabs): GET /api/agents/:name/runs (list) and
// GET /api/agents/:name/runs/:rid (detail). Both are scoped by the resolved
// agent_id (assistant_id) so a caller cannot enumerate another agent's runs.
// The rbac middleware (RequireAgentRole read+) admits the request; the handler
// re-resolves :name → agent_id via rbacStore (the middleware does not expose it).

// runListItem is the JSON shape of one LogsTab row (mirrors run.RunListItem).
type runListItem struct {
	RunID          string `json:"run_id"`
	AgentID        string `json:"agent_id"`
	ThreadID       string `json:"thread_id"`
	Status         string `json:"status"`
	Source         string `json:"source"`
	CallerAgentID  string `json:"caller_agent_id,omitempty"`
	OperatorUserID string `json:"operator_user_id,omitempty"`
	DurationMs     int64  `json:"duration_ms"`
	InputTokens    int32  `json:"input_tokens"`
	OutputTokens   int32  `json:"output_tokens"`
	TotalTokens    int32  `json:"total_tokens"`
	ErrorMessage   string `json:"error_message,omitempty"`
	CreatedAt      string `json:"created_at"`
	CompletedAt    string `json:"completed_at,omitempty"`
}

type runListResponse struct {
	Items    []runListItem `json:"items"`
	Total    int64         `json:"total"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

type runEventItem struct {
	EventID   string `json:"event_id"`
	RunID     string `json:"run_id"`
	Seq       int64  `json:"seq"`
	EventType string `json:"event_type"`
	Data      any    `json:"data"`
	CreatedAt string `json:"created_at"`
}

type runDetailResponse struct {
	RunID        string         `json:"run_id"`
	AgentID      string         `json:"agent_id"`
	ThreadID     string         `json:"thread_id"`
	Status       string         `json:"status"`
	Source       string         `json:"source"`
	Input        any            `json:"input"`
	Output       any            `json:"output"`
	Metadata     any            `json:"metadata"`
	DurationMs   int64          `json:"duration_ms"`
	InputTokens  int32          `json:"input_tokens"`
	OutputTokens int32          `json:"output_tokens"`
	TotalTokens  int32          `json:"total_tokens"`
	ErrorMessage string         `json:"error_message,omitempty"`
	CreatedAt    string         `json:"created_at"`
	CompletedAt  string         `json:"completed_at,omitempty"`
	Events       []runEventItem `json:"events"`
}

// listRuns handles GET /api/agents/:name/runs. Returns a paginated run history
// (newest first) with optional status/source filters. 503 when the admin run
// store is not wired (admin pre-add-web-agent-detail-tabs / tests).
func (h *Handler) listRuns(c *gin.Context) {
	if h.adminRuns == nil {
		httperr.Respond(c, httperr.New(http.StatusServiceUnavailable, "run_history_disabled", "run history not configured"))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	page, pageSize, offset := parsePage(c)
	items, total, err := h.adminRuns.ListRuns(c.Request.Context(), run.RunListFilter{
		AgentID:  agentID,
		Status:   c.Query("status"),
		Source:   c.Query("source"),
		PageSize: pageSize,
		Offset:   offset,
	})
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	out := make([]runListItem, 0, len(items))
	for _, it := range items {
		out = append(out, runListItem{
			RunID:          it.RunID,
			AgentID:        it.AgentID,
			ThreadID:       it.ThreadID,
			Status:         it.Status,
			Source:         it.Source,
			CallerAgentID:  it.CallerAgentID,
			OperatorUserID: it.OperatorUserID,
			DurationMs:     it.DurationMs,
			InputTokens:    it.InputTokens,
			OutputTokens:   it.OutputTokens,
			TotalTokens:    it.TotalTokens,
			ErrorMessage:   it.ErrorMessage,
			CreatedAt:      it.CreatedAt.UTC().Format(timeRFC3339),
		})
	}
	respond(c, http.StatusOK, runListResponse{Items: out, Total: total, Page: page, PageSize: pageSize})
}

// getRun handles GET /api/agents/:name/runs/:rid. Returns the full run row +
// event stream for the RunDetailDrawer. 404 when the run does not exist or
// belongs to another agent (scoped read, no enumeration leak).
func (h *Handler) getRun(c *gin.Context) {
	if h.adminRuns == nil {
		httperr.Respond(c, httperr.New(http.StatusServiceUnavailable, "run_history_disabled", "run history not configured"))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	d, err := h.adminRuns.GetRunDetail(c.Request.Context(), agentID, c.Param("rid"))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	events := make([]runEventItem, 0, len(d.Events))
	for _, e := range d.Events {
		events = append(events, runEventItem{
			EventID:   e.EventID,
			RunID:     e.RunID,
			Seq:       e.Seq,
			EventType: e.EventType,
			Data:      rawJSON(e.Payload),
			CreatedAt: e.CreatedAt.UTC().Format(timeRFC3339),
		})
	}
	resp := runDetailResponse{
		RunID:        d.RunID,
		AgentID:      d.AgentID,
		ThreadID:     d.ThreadID,
		Status:       d.Status,
		Source:       d.Source,
		Input:        rawJSON(d.Input),
		Output:       rawJSON(d.Output),
		Metadata:     rawJSON(d.Metadata),
		DurationMs:   d.DurationMs,
		InputTokens:  d.InputTokens,
		OutputTokens: d.OutputTokens,
		TotalTokens:  d.TotalTokens,
		ErrorMessage: d.ErrorMessage,
		CreatedAt:    d.CreatedAt.UTC().Format(timeRFC3339),
		Events:       events,
	}
	if d.CompletedAt != nil {
		resp.CompletedAt = d.CompletedAt.UTC().Format(timeRFC3339)
	}
	respond(c, http.StatusOK, resp)
}

// rawJSON surfaces a json.RawMessage as a generic any (so gin marshals it as
// raw JSON, not base64). nil → nil (the field is omitted via omitempty where
// appropriate, or rendered as null otherwise).
func rawJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}
