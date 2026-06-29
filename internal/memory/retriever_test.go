package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeStore is an in-memory memory.Store for retriever/extractor unit tests.
type fakeStore struct {
	contextRows []Memory
	keyword     []Memory
	vector      []Memory
	recent      []Memory

	// call counters
	selectContextCalls int
	keywordCalls       int
	vectorCalls        int

	// injectable errors
	contextErr     error
	keywordErr     error
	vectorErr      error
	vectorEmbedArg []float32
}

func (s *fakeStore) UpsertContext(ctx context.Context, p UpsertContextParams) error {
	return nil
}
func (s *fakeStore) UpsertFact(ctx context.Context, p UpsertFactParams) error { return nil }
func (s *fakeStore) UpdateFactConfidence(ctx context.Context, id int64, c float64) (int64, error) {
	return 1, nil
}
func (s *fakeStore) SelectRecentMemories(ctx context.Context, uid, agentID string, limit int32) ([]Memory, error) {
	return s.recent, nil
}
func (s *fakeStore) SelectContext(ctx context.Context, uid, agentID string, limit int32) ([]Memory, error) {
	s.selectContextCalls++
	if s.contextErr != nil {
		return nil, s.contextErr
	}
	return s.contextRows, nil
}
func (s *fakeStore) SearchFactsKeyword(ctx context.Context, p SearchFactsParams) ([]Memory, error) {
	s.keywordCalls++
	if s.keywordErr != nil {
		return nil, s.keywordErr
	}
	return s.keyword, nil
}
func (s *fakeStore) SearchFactsVector(ctx context.Context, p SearchFactsVectorParams) ([]Memory, error) {
	s.vectorCalls++
	s.vectorEmbedArg = p.Embedding
	if s.vectorErr != nil {
		return nil, s.vectorErr
	}
	return s.vector, nil
}
func (s *fakeStore) DeleteMemoriesByUserAgent(ctx context.Context, uid, agentID string) (int64, error) {
	return 0, nil
}

func TestRetrieve_ContextAndFactsParallel(t *testing.T) {
	store := &fakeStore{
		contextRows: []Memory{{ID: 1, MemoryType: ContextTopOfMind, Content: "user is busy", UpdatedAt: time.Now()}},
		keyword:     []Memory{{ID: 10, Content: "likes formal tone", Confidence: 0.9}},
		vector:      []Memory{{ID: 10, Content: "likes formal tone", Confidence: 0.9}, {ID: 11, Content: "works at acme", Confidence: 0.8}},
	}
	emb := &fakeEmbedder{}
	r := NewRetriever(store, emb, DefaultRetrieverConfig())

	m, err := r.Retrieve(context.Background(), "u1", "agent-A", "hello")
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(m.Context) != 1 {
		t.Errorf("context len = %d, want 1", len(m.Context))
	}
	if store.selectContextCalls != 1 || store.keywordCalls != 1 || store.vectorCalls != 1 {
		t.Errorf("branches not all called: ctx=%d kw=%d vec=%d", store.selectContextCalls, store.keywordCalls, store.vectorCalls)
	}
	if len(m.Facts) == 0 {
		t.Error("expected fused facts, got none")
	}
	// Top fact is ID 10 (appears in both branches → highest RRF).
	if m.Facts[0].ID != 10 {
		t.Errorf("top fact ID = %d, want 10 (in both branches)", m.Facts[0].ID)
	}
}

// Scenario: 无 embedder → 降级仅返回 context，不调 fact 分支。
func TestRetrieve_NilEmbedderContextOnly(t *testing.T) {
	store := &fakeStore{
		contextRows: []Memory{{ID: 1, MemoryType: ContextTopOfMind, Content: "ctx"}},
		keyword:     []Memory{{ID: 10, Content: "should not appear"}},
	}
	r := NewRetriever(store, nil, DefaultRetrieverConfig())

	m, err := r.Retrieve(context.Background(), "u1", "agent-A", "hello")
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(m.Context) != 1 {
		t.Errorf("context len = %d, want 1", len(m.Context))
	}
	if len(m.Facts) != 0 {
		t.Errorf("facts should be empty without embedder, got %d", len(m.Facts))
	}
	if store.keywordCalls != 0 || store.vectorCalls != 0 {
		t.Error("fact branches must not run without an embedder")
	}
}

// Scenario: embedder 失败 → 降级仅返回 context（fact 分支 error 被吞，run 仍成功）。
func TestRetrieve_EmbedderErrorDegrades(t *testing.T) {
	store := &fakeStore{
		contextRows: []Memory{{ID: 1, MemoryType: ContextTopOfMind, Content: "ctx"}},
	}
	emb := &fakeEmbedder{err: errors.New("embed down")}
	r := NewRetriever(store, emb, DefaultRetrieverConfig())

	m, err := r.Retrieve(context.Background(), "u1", "agent-A", "hello")
	if err != nil {
		t.Fatalf("Retrieve should degrade not fail: %v", err)
	}
	if len(m.Context) != 1 {
		t.Errorf("context should still load on embedder error, got %d", len(m.Context))
	}
	if len(m.Facts) != 0 {
		t.Errorf("facts should be empty on embedder error, got %d", len(m.Facts))
	}
}

// Scenario: 空 queryText → 不调 fact 分支（无意义 embedding）。
func TestRetrieve_EmptyQuerySkipsFacts(t *testing.T) {
	store := &fakeStore{contextRows: []Memory{{ID: 1, MemoryType: ContextTopOfMind, Content: "ctx"}}}
	emb := &fakeEmbedder{}
	r := NewRetriever(store, emb, DefaultRetrieverConfig())

	m, err := r.Retrieve(context.Background(), "u1", "agent-A", "  ")
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if store.keywordCalls != 0 || store.vectorCalls != 0 {
		t.Error("empty query must skip fact branches")
	}
	if len(m.Context) != 1 {
		t.Errorf("context len = %d, want 1", len(m.Context))
	}
}

func TestRenderPrompt(t *testing.T) {
	m := &Memories{
		Context: []Memory{{MemoryType: ContextTopOfMind, Content: "busy"}},
		Facts:   []Memory{{Content: "likes formal"}},
	}
	got := RenderPrompt("You are an agent.", m)
	if !strings.Contains(got, "## Memory") || !strings.Contains(got, "busy") || !strings.Contains(got, "likes formal") {
		t.Errorf("RenderPrompt missing sections: %q", got)
	}
}

func TestRenderPrompt_NoMemories(t *testing.T) {
	if got := RenderPrompt("soul", nil); got != "soul" {
		t.Errorf("nil memories should return soul unchanged, got %q", got)
	}
	if got := RenderPrompt("soul", &Memories{}); got != "soul" {
		t.Errorf("empty memories should return soul unchanged, got %q", got)
	}
}
