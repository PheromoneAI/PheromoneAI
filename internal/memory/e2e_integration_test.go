//go:build integration

package memory_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// e2eFixedEmbedder returns a deterministic 1536-dim vector keyed off the text's
// first byte, so a fact and a query sharing a first letter land at the same
// vector (the vector branch returns them as nearest neighbors).
type e2eFixedEmbedder struct{}

func (e2eFixedEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	v := make([]float32, 1536)
	if len(text) > 0 {
		v[0] = float32(text[0])
	}
	return v, nil
}
func (e2eFixedEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, _ := e2eFixedEmbedder{}.Embed(ctx, t)
		out[i] = v
	}
	return out, nil
}
func (e2eFixedEmbedder) Model() string { return "e2e-fixed" }

// e2eSeedAgent inserts a team + agent row so agent_memories.agent_id FK holds.
func e2eSeedAgent(t *testing.T, c *pg.Client) {
	t.Helper()
	ctx := context.Background()
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','Team1','u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES ('agent_1','writer','t1','u_owner') ON CONFLICT DO NOTHING;
	`)
	require.NoError(t, err)
}

// Scenario (spec 16.1): 完整链路 — run1 完成入队 → ExtractorLoop 提取写入 PG →
// 下一个 run 检索命中。LLM 用 scripted fake（避免 live API）。
func TestMemory_E2E_EnqueueExtractRetrieve(t *testing.T) {
	ctx := context.Background()

	// Fresh PG (pgvector) + Redis.
	pgh := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, pgh.ConnString)
	pgClient, err := pg.Open(ctx, configFromConnString(t, pgh.ConnString))
	require.NoError(t, err)
	t.Cleanup(pgClient.Close)
	e2eSeedAgent(t, pgClient)
	store := pg.NewMemoryStore(pgClient.Pool)

	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })

	queue := memory.NewRedisQueue(rdb.Client)
	mw := memory.NewMiddleware(queue, rdb.Client, memory.MiddlewareConfig{
		ContextTTLSeconds: 300, DebounceSeconds: 0,
	}, nil)

	// run1: user says "I prefer python" → middleware SETs ctx + ZADDs queue.
	mw.OnRunEnd(ctx, memory.OnRunEndParams{
		UID: "u1", AgentID: "agent_1", ThreadID: "thread-1",
		Output:        "got it, python it is",
		InputMessages: []memory.Message{{Role: "user", Content: "I prefer python"}},
	})

	// ExtractorLoop with a scripted LLM extracting one fact. PollBaseSec=0 so the
	// loop spins fast; the first tick fires immediately and drains the backlog.
	extLLM := &e2eScriptedLLM{result: &memory.ExtractionResult{
		Facts: []memory.ExtractedFact{{Content: "prefers python", Category: "preference", Confidence: 0.9}},
	}}
	extractor := memory.NewExtractor(
		queue, store, e2eFixedEmbedder{}, extLLM, rdb.Client,
		memory.ExtractorConfig{PollBaseSec: 0.01, PollJitterSec: 0, BatchSize: 5, RecentLimit: 50},
		nil, nil,
	)

	// Run the loop briefly — the immediate first tick drains the one member.
	loopCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	_ = extractor.RunLoop(loopCtx)

	// The fact should now be in agent_memories.
	recent, err := store.SelectRecentMemories(ctx, "u1", "agent_1", 50)
	require.NoError(t, err)
	require.NotEmpty(t, recent, "extraction should have written a fact")
	var factContent string
	for _, m := range recent {
		if m.MemoryType == memory.FactType {
			factContent = m.Content
		}
	}
	require.Equal(t, "prefers python", factContent)

	// run2: retrieve with a "python" query → vector search finds the fact
	// (both "prefers python" and "python" start with 'p' → same vector).
	retriever := memory.NewRetriever(store, e2eFixedEmbedder{}, memory.DefaultRetrieverConfig())
	mem, err := retriever.Retrieve(ctx, "u1", "agent_1", "python")
	require.NoError(t, err)
	require.NotEmpty(t, mem.Facts, "retriever should find the extracted fact via vector search")
	require.Equal(t, "prefers python", mem.Facts[0].Content)

	// ctx key cleaned up + queue drained.
	n, err := rdb.Client.Exists(ctx, "memory:ctx:u1:agent_1:thread-1").Result()
	require.NoError(t, err)
	require.Zero(t, n, "ctx key should be DELeted after extraction")
	size, err := queue.Size(ctx)
	require.NoError(t, err)
	require.Zero(t, size, "queue should be empty after the tick")
}

// e2eScriptedLLM returns a fixed ExtractionResult for every Extract call.
type e2eScriptedLLM struct {
	result *memory.ExtractionResult
}

func (l *e2eScriptedLLM) Extract(ctx context.Context, prompt string) (*memory.ExtractionResult, error) {
	return l.result, nil
}
