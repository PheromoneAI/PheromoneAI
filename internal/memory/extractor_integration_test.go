//go:build integration

package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// scriptedLLM returns a fixed ExtractionResult (or an error) for every Extract
// call. It implements ExtractorLLM.
type scriptedLLM struct {
	result *ExtractionResult
	err    error
	calls  int
}

func (l *scriptedLLM) Extract(ctx context.Context, prompt string) (*ExtractionResult, error) {
	l.calls++
	if l.err != nil {
		return nil, l.err
	}
	return l.result, nil
}

// captureStore records Upsert calls; its reads return scripted data.
type captureStore struct {
	*fakeStore
	upsertContextCalls []UpsertContextParams
	upsertFactCalls    []UpsertFactParams
	updateConfCalls    []int64
}

func newCaptureStore() *captureStore {
	return &captureStore{fakeStore: &fakeStore{}}
}

func (s *captureStore) UpsertContext(ctx context.Context, p UpsertContextParams) error {
	s.upsertContextCalls = append(s.upsertContextCalls, p)
	return nil
}
func (s *captureStore) UpsertFact(ctx context.Context, p UpsertFactParams) error {
	s.upsertFactCalls = append(s.upsertFactCalls, p)
	return nil
}
func (s *captureStore) UpdateFactConfidence(ctx context.Context, id int64, c float64) (int64, error) {
	s.updateConfCalls = append(s.updateConfCalls, id)
	return 1, nil
}

// setupExtractor builds an extractor over a fresh testcontainers Redis with the
// given LLM + embedder. The ctx key is pre-populated so loadContext finds it.
func setupExtractor(t *testing.T, llm ExtractorLLM, emb Embedder) (*defaultExtractor, *captureStore) {
	t.Helper()
	rdb := newRedisClientInternal(t)
	store := newCaptureStore()
	cfg := DefaultExtractorConfig()
	e := &defaultExtractor{
		queue: nil, store: store, embedder: emb, llm: llm, rdb: rdb.Client,
		cfg: cfg, metrics: NewMetrics(nil), logger: testLogger(), rand: func() float64 { return 0 },
	}
	return e, store
}

// Scenario: happy path — SCAN ctx key 有 → LLM 返回 JSON → UPSERT context + fact → ctx key DEL。
func TestExtractAndStore_HappyPath(t *testing.T) {
	ctx := context.Background()
	llm := &scriptedLLM{result: &ExtractionResult{
		TopOfMind: &contextField{Summary: "user is busy", ShouldUpdate: true},
		Facts:     []ExtractedFact{{Content: "likes python", Category: "preference", Confidence: 0.9}},
	}}
	emb := &fakeEmbedder{}
	e, store := setupExtractor(t, llm, emb)

	// Pre-populate the ctx key the middleware would have SET.
	dialogue := []Message{{Role: "user", Content: "I use python"}}
	data, _ := jsonMarshal(dialogue)
	require.NoError(t, e.rdb.Set(ctx, "memory:ctx:u1:agent-A:thread-1", data, 0).Err())

	e.extractAndStore(ctx, QueueMember{UID: "u1", AgentID: "agent-A"})

	require.Equal(t, 1, llm.calls, "LLM should be called once")
	require.NotEmpty(t, store.upsertContextCalls, "context should be upserted")
	require.Equal(t, ContextTopOfMind, store.upsertContextCalls[0].MemoryType)
	require.Equal(t, "user is busy", store.upsertContextCalls[0].Content)
	require.Len(t, store.upsertFactCalls, 1)
	require.Equal(t, "likes python", store.upsertFactCalls[0].Content)
	require.NotEmpty(t, store.upsertFactCalls[0].Embedding, "fact should be embedded")

	// ctx key should be DELeted after extraction.
	n, err := e.rdb.Exists(ctx, "memory:ctx:u1:agent-A:thread-1").Result()
	require.NoError(t, err)
	require.Zero(t, n, "ctx key should be cleaned up")
}

// Scenario: SCAN ctx keys 空（TTL 过期）→ skip，不调 LLM。
func TestExtractAndStore_EmptyContextSkips(t *testing.T) {
	ctx := context.Background()
	llm := &scriptedLLM{result: &ExtractionResult{}}
	e, store := setupExtractor(t, llm, nil)

	e.extractAndStore(ctx, QueueMember{UID: "u1", AgentID: "agent-A"})

	require.Zero(t, llm.calls, "LLM must not be called when context is empty")
	require.Empty(t, store.upsertContextCalls)
	require.Empty(t, store.upsertFactCalls)
}

// Scenario: LLM 返回非 JSON → skip，不 persist。
func TestExtractAndStore_LLMInvalidJSONSkips(t *testing.T) {
	ctx := context.Background()
	llm := &scriptedLLM{err: errors.New("no json in response")}
	e, store := setupExtractor(t, llm, nil)

	dialogue := []Message{{Role: "user", Content: "x"}}
	data, _ := jsonMarshal(dialogue)
	require.NoError(t, e.rdb.Set(ctx, "memory:ctx:u1:agent-A:t1", data, 0).Err())

	e.extractAndStore(ctx, QueueMember{UID: "u1", AgentID: "agent-A"})

	require.Empty(t, store.upsertFactCalls, "no persist on LLM failure")
}

// Scenario: update_existing → UpdateFactConfidence，不新建 fact 行。
func TestExtractAndStore_UpdateExistingMerges(t *testing.T) {
	ctx := context.Background()
	llm := &scriptedLLM{result: &ExtractionResult{
		Facts: []ExtractedFact{
			{Content: "likes python", Category: "preference", Confidence: 0.95, UpdateExisting: "id_7"},
		},
	}}
	e, store := setupExtractor(t, llm, &fakeEmbedder{})
	dialogue := []Message{{Role: "user", Content: "x"}}
	data, _ := jsonMarshal(dialogue)
	require.NoError(t, e.rdb.Set(ctx, "memory:ctx:u1:agent-A:t1", data, 0).Err())

	e.extractAndStore(ctx, QueueMember{UID: "u1", AgentID: "agent-A"})

	require.Equal(t, []int64{7}, store.updateConfCalls, "should bump fact id_7 confidence")
	require.Empty(t, store.upsertFactCalls, "update_existing must not create a new fact row")
}

// Scenario: RunLoop ctx 取消 → 退出。
func TestExtractor_RunLoopExitsOnCancel(t *testing.T) {
	llm := &scriptedLLM{result: &ExtractionResult{}}
	e, _ := setupExtractor(t, llm, nil)
	// Use a queue that returns no members so the loop spins on the timer.
	e.queue = &emptyQueue{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = e.RunLoop(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-timeAfterChan(5 * time.Second):
		t.Fatal("RunLoop did not exit on ctx cancel")
	}
}
