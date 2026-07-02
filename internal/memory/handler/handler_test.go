package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
)

// fakeStore records calls + returns scripted rows.
type fakeStore struct {
	recent    []memory.Memory
	deleteN   int64
	deleteErr error
	gotDelete []string // uid, agentID pairs
}

func (s *fakeStore) UpsertContext(ctx context.Context, p memory.UpsertContextParams) error {
	return nil
}
func (s *fakeStore) UpsertFact(ctx context.Context, p memory.UpsertFactParams) error { return nil }
func (s *fakeStore) UpdateFactConfidence(ctx context.Context, id int64, c float64) (int64, error) {
	return 1, nil
}
func (s *fakeStore) SelectRecentMemories(ctx context.Context, uid, agentID string, limit int32) ([]memory.Memory, error) {
	return s.recent, nil
}
func (s *fakeStore) SelectContext(ctx context.Context, uid, agentID string, limit int32) ([]memory.Memory, error) {
	return nil, nil
}
func (s *fakeStore) SearchFactsKeyword(ctx context.Context, p memory.SearchFactsParams) ([]memory.Memory, error) {
	return nil, nil
}
func (s *fakeStore) SearchFactsVector(ctx context.Context, p memory.SearchFactsVectorParams) ([]memory.Memory, error) {
	return nil, nil
}
func (s *fakeStore) DeleteMemoriesByUserAgent(ctx context.Context, uid, agentID string) (int64, error) {
	s.gotDelete = []string{uid, agentID}
	if s.deleteErr != nil {
		return 0, s.deleteErr
	}
	return s.deleteN, nil
}

// fakeQueue records Enqueue calls.
type fakeQueue struct {
	enqueued  []memory.QueueMember
	debounces []int
}

func (q *fakeQueue) Enqueue(ctx context.Context, uid, agentID string, debounceSec int) error {
	q.enqueued = append(q.enqueued, memory.QueueMember{UID: uid, AgentID: agentID})
	q.debounces = append(q.debounces, debounceSec)
	return nil
}
func (q *fakeQueue) Claim(ctx context.Context, batchSize int) ([]memory.QueueMember, error) {
	return nil, nil
}
func (q *fakeQueue) Size(ctx context.Context) (int, error) { return 0, nil }

// fakeRBACStore implements rbac.Store for handler tests (only ResolveAgent
// matters; the RBAC middleware is bypassed in these unit tests).
type fakeRBACStore struct {
	res rbac.AgentResolution
	err error
}

func (s *fakeRBACStore) GetTeamMemberRole(ctx context.Context, teamID, userID string) (string, error) {
	return "", rbac.ErrNotFound
}
func (s *fakeRBACStore) IsTeamOwner(ctx context.Context, teamID, userID string) (bool, error) {
	return false, nil
}
func (s *fakeRBACStore) GetAgentMemberRole(ctx context.Context, agentID, userID string) (string, error) {
	return "", rbac.ErrNotFound
}
func (s *fakeRBACStore) GetAgentTeamID(ctx context.Context, agentID string) (string, error) {
	return "", rbac.ErrNotFound
}
func (s *fakeRBACStore) ResolveAgent(ctx context.Context, p rbac.ResolveAgentParams) (rbac.AgentResolution, error) {
	return s.res, s.err
}

// newTestHandler builds a Handler with fakes + a gin engine whose routes mount
// WITHOUT the RBAC middleware (RBAC is covered by integration tests). The shim
// sets :name from the route. queue is memory.Queue (interface) so a nil argument
// is a true nil interface (not a typed *fakeQueue(nil), which would bypass the
// nil-check in ExtractNow).
func newTestHandler(t *testing.T, store *fakeStore, queue memory.Queue, rbacStore rbac.Store) (*Handler, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewHandler(store, queue, rbacStore, nil)
	r := gin.New()
	g := r.Group("")
	// Mount routes directly (no RequireAgentRole) — unit tests exercise the
	// handler logic, not the middleware.
	agents := g.Group("/api/agents/:name/memories")
	agents.GET("", h.ListMemories)
	agents.DELETE("", h.DeleteMemories)
	agents.POST("/extract", h.ExtractNow)
	return h, r
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	r.ServeHTTP(w, req)
	return w
}

func TestListMemories_ReturnsDTOsWithoutEmbedding(t *testing.T) {
	store := &fakeStore{recent: []memory.Memory{
		{ID: 1, MemoryType: "fact", Content: "likes python", Confidence: 0.9},
		{ID: 2, MemoryType: "top_of_mind", Content: "busy"},
	}}
	rbacStore := &fakeRBACStore{res: rbac.AgentResolution{AgentID: "agent_1"}}
	_, r := newTestHandler(t, store, nil, rbacStore)

	w := do(t, r, http.MethodGet, "/api/agents/rewriter/memories?uid=u1")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(resp.Items))
	}
	// No embedding field in the DTO.
	for _, item := range resp.Items {
		if _, ok := item["embedding"]; ok {
			t.Error("response must not include embedding field")
		}
	}
}

func TestListMemories_MissingUID(t *testing.T) {
	rbacStore := &fakeRBACStore{res: rbac.AgentResolution{AgentID: "agent_1"}}
	store := &fakeStore{}
	_, r := newTestHandler(t, store, nil, rbacStore)

	w := do(t, r, http.MethodGet, "/api/agents/rewriter/memories")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestListMemories_AgentNotFound(t *testing.T) {
	rbacStore := &fakeRBACStore{err: rbac.ErrNotFound}
	store := &fakeStore{}
	_, r := newTestHandler(t, store, nil, rbacStore)

	w := do(t, r, http.MethodGet, "/api/agents/ghost/memories?uid=u1")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), "agent_not_found") {
		t.Errorf("body should mention agent_not_found: %s", w.Body.String())
	}
}

func TestDeleteMemories_ClearsAndAudits(t *testing.T) {
	store := &fakeStore{deleteN: 3}
	rbacStore := &fakeRBACStore{res: rbac.AgentResolution{AgentID: "agent_1"}}
	_, r := newTestHandler(t, store, nil, rbacStore)

	w := do(t, r, http.MethodDelete, "/api/agents/rewriter/memories?uid=u1")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	if len(store.gotDelete) != 2 || store.gotDelete[0] != "u1" || store.gotDelete[1] != "agent_1" {
		t.Errorf("delete args = %v, want [u1 agent_1]", store.gotDelete)
	}
}

func TestExtractNow_EnqueuesScoreNow(t *testing.T) {
	queue := &fakeQueue{}
	rbacStore := &fakeRBACStore{res: rbac.AgentResolution{AgentID: "agent_1"}}
	store := &fakeStore{}
	_, r := newTestHandler(t, store, queue, rbacStore)

	w := do(t, r, http.MethodPost, "/api/agents/rewriter/memories/extract?uid=u1")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if len(queue.enqueued) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(queue.enqueued))
	}
	if queue.debounces[0] != 0 {
		t.Errorf("debounce = %d, want 0 (score=now)", queue.debounces[0])
	}
}

func TestExtractNow_DisabledWhenQueueNil(t *testing.T) {
	rbacStore := &fakeRBACStore{res: rbac.AgentResolution{AgentID: "agent_1"}}
	store := &fakeStore{}
	_, r := newTestHandler(t, store, nil, rbacStore)

	w := do(t, r, http.MethodPost, "/api/agents/rewriter/memories/extract?uid=u1")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}

// Ensure fakeRBACStore satisfies rbac.Store (compile-time).
var _ rbac.Store = (*fakeRBACStore)(nil)
