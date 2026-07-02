package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
)

// fakeAdminRunStore is an in-memory run.AdminRunStore for the LogsTab handler
// tests (no PG dependency). It returns canned data and records the last filter.
type fakeAdminRunStore struct {
	items      []run.RunListItem
	total      int64
	detail     run.RunDetail
	err        error
	lastFilter run.RunListFilter
}

func (f *fakeAdminRunStore) ListRuns(_ context.Context, flt run.RunListFilter) ([]run.RunListItem, int64, error) {
	f.lastFilter = flt
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.items, f.total, nil
}

func (f *fakeAdminRunStore) GetRunDetail(_ context.Context, agentID, runID string) (run.RunDetail, error) {
	if f.err != nil {
		return run.RunDetail{}, f.err
	}
	if agentID != f.detail.AgentID || runID != f.detail.RunID {
		return run.RunDetail{}, run.ErrRunNotFound
	}
	return f.detail, nil
}

// newRunsTestHandler seeds a draft agent "writer" owned by u_owner and returns
// a handler + router authenticated as u_owner (agent admin → read+ admitted).
func newRunsTestHandler(t *testing.T) (*Handler, *fakeAgentStore) {
	t.Helper()
	store := newFakeAgentStore()
	seedTeamMember(store, "t1", "u_owner", "member")
	seedAgent(store, "agent-1", "t1", "writer", "u_owner")
	h, _ := newTestHandler(t, store)
	return h, store
}

// TestListRuns_ReturnsItems verifies GET /api/agents/:name/runs returns the
// page + total.
func TestListRuns_ReturnsItems(t *testing.T) {
	h, _ := newRunsTestHandler(t)
	now := time.Now().UTC()
	h.SetAdminRunStore(&fakeAdminRunStore{
		items: []run.RunListItem{
			{RunID: "run-1", AgentID: "agent-1", ThreadID: "sandbox-x", Status: "success", Source: "sandbox", DurationMs: 1200, TotalTokens: 42, CreatedAt: now},
		},
		total: 1,
	})
	r := authRouter(h, "u_owner", false)

	w := doJSON(t, r, http.MethodGet, "/api/agents/writer/runs", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp runListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Items) != 1 || resp.Items[0].RunID != "run-1" {
		t.Fatalf("unexpected items: %+v", resp.Items)
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1", resp.Total)
	}
}

// TestListRuns_NotWired_503 verifies the nil-store guard returns 503.
func TestListRuns_NotWired_503(t *testing.T) {
	h, _ := newRunsTestHandler(t)
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodGet, "/api/agents/writer/runs", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}

// TestGetRun_NotFound_404 verifies a scoped miss maps to run_not_found (404).
func TestGetRun_NotFound_404(t *testing.T) {
	h, _ := newRunsTestHandler(t)
	h.SetAdminRunStore(&fakeAdminRunStore{err: run.ErrRunNotFound})
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodGet, "/api/agents/writer/runs/run-missing", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), "run_not_found") {
		t.Fatalf("body = %s, want run_not_found", w.Body.String())
	}
}

// TestGetRun_ReturnsDetailWithEvents verifies the detail response carries the
// event stream + input/output/metadata as raw JSON.
func TestGetRun_ReturnsDetailWithEvents(t *testing.T) {
	h, _ := newRunsTestHandler(t)
	h.SetAdminRunStore(&fakeAdminRunStore{
		detail: run.RunDetail{
			RunID:       "run-1",
			AgentID:     "agent-1",
			ThreadID:    "sandbox-x",
			Status:      "success",
			Source:      "sandbox",
			Input:       json.RawMessage(`[{"role":"user","content":"hi"}]`),
			Output:      json.RawMessage(`"hello"`),
			Metadata:    json.RawMessage(`{"sandbox":true}`),
			DurationMs:  1200,
			TotalTokens: 42,
			Events: []run.RunEventRecord{
				{EventID: "1", RunID: "run-1", Seq: 0, EventType: "token", Payload: json.RawMessage(`{"content":"hello"}`)},
			},
		},
	})
	r := authRouter(h, "u_owner", false)
	w := doJSON(t, r, http.MethodGet, "/api/agents/writer/runs/run-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp runDetailResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.RunID != "run-1" || len(resp.Events) != 1 {
		t.Fatalf("unexpected detail: %+v", resp)
	}
}
