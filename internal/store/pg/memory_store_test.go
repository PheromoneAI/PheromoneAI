//go:build integration

package pg_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newMemoryDB migrates a fresh pgvector container and returns a MemoryStore.
// agent_memories (migration 0004) + the vector extension (0001) back the
// queries; the agents FK needs a seed agent row.
func newMemoryDB(t *testing.T) (*pg.Client, *pg.MemoryStore) {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, configFromConnString(t, h.ConnString))
	require.NoError(t, err)
	t.Cleanup(c.Close)
	return c, pg.NewMemoryStore(c.Pool)
}

func seedMemoryAgent(t *testing.T, c *pg.Client) {
	t.Helper()
	ctx := context.Background()
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','Team1','u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO agents (agent_id, name, team_id, created_by) VALUES ('agent_1','writer','t1','u_owner') ON CONFLICT DO NOTHING;
	`)
	require.NoError(t, err)
}

// Scenario: UpsertContext 幂等 — 同 (uid,agent_id,memory_type) 二次写覆盖 content。
func TestMemoryStore_UpsertContextIdempotent(t *testing.T) {
	c, s := newMemoryDB(t)
	seedMemoryAgent(t, c)
	ctx := context.Background()

	require.NoError(t, s.UpsertContext(ctx, memory.UpsertContextParams{
		UID: "u1", AgentID: "agent_1", MemoryType: memory.ContextTopOfMind, Content: "old",
	}))
	require.NoError(t, s.UpsertContext(ctx, memory.UpsertContextParams{
		UID: "u1", AgentID: "agent_1", MemoryType: memory.ContextTopOfMind, Content: "new",
	}))

	rows, err := s.SelectContext(ctx, "u1", "agent_1", 6)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "new", rows[0].Content)
}

// Scenario: UpsertFact content_md5 去重 — 相同 content 二次写 GREATEST confidence，不新增行。
func TestMemoryStore_UpsertFactDedup(t *testing.T) {
	c, s := newMemoryDB(t)
	seedMemoryAgent(t, c)
	ctx := context.Background()

	emb := make([]float32, 1536)
	emb[0] = 1
	md5 := memory.ContentMD5("likes formal tone")

	require.NoError(t, s.UpsertFact(ctx, memory.UpsertFactParams{
		UID: "u1", AgentID: "agent_1", Content: "likes formal tone",
		ContentMD5: md5, Confidence: 0.7, Embedding: emb,
	}))
	// Same content, higher confidence → UPDATE not INSERT.
	require.NoError(t, s.UpsertFact(ctx, memory.UpsertFactParams{
		UID: "u1", AgentID: "agent_1", Content: "likes formal tone",
		ContentMD5: md5, Confidence: 0.9, Embedding: emb,
	}))

	recent, err := s.SelectRecentMemories(ctx, "u1", "agent_1", 50)
	require.NoError(t, err)
	require.Len(t, recent, 1, "duplicate content must not create a second row")
	require.InDelta(t, 0.9, recent[0].Confidence, 1e-9, "confidence should be the GREATEST")
}

// Scenario: SearchFactsVector 用 pgvector <=> 返回最近邻（真 pgvector 路径）。
func TestMemoryStore_SearchFactsVector(t *testing.T) {
	c, s := newMemoryDB(t)
	seedMemoryAgent(t, c)
	ctx := context.Background()

	// Three facts with distinct embeddings in 1536-dim space.
	near := make([]float32, 1536)
	near[0] = 1
	other := make([]float32, 1536)
	other[1] = 1
	far := make([]float32, 1536)
	far[2] = 1

	for _, f := range []struct {
		content string
		emb     []float32
	}{
		{"near fact", near},
		{"other fact", other},
		{"far fact", far},
	} {
		require.NoError(t, s.UpsertFact(ctx, memory.UpsertFactParams{
			UID: "u1", AgentID: "agent_1", Content: f.content,
			ContentMD5: memory.ContentMD5(f.content), Confidence: 0.8, Embedding: f.emb,
		}))
	}

	// Query vector ≈ "near" → near fact ranks first.
	query := make([]float32, 1536)
	query[0] = 1
	hits, err := s.SearchFactsVector(ctx, memory.SearchFactsVectorParams{
		UID: "u1", AgentID: "agent_1", Embedding: query, Limit: 3,
	})
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	require.Equal(t, "near fact", hits[0].Content, "<=> must return the nearest neighbor first")
}

// Scenario: SearchFactsKeyword 用 to_tsvector @@ plainto_tsquery 命中文本。
func TestMemoryStore_SearchFactsKeyword(t *testing.T) {
	c, s := newMemoryDB(t)
	seedMemoryAgent(t, c)
	ctx := context.Background()

	emb := make([]float32, 1536)
	require.NoError(t, s.UpsertFact(ctx, memory.UpsertFactParams{
		UID: "u1", AgentID: "agent_1", Content: "user prefers python language",
		ContentMD5: memory.ContentMD5("user prefers python language"), Confidence: 0.8, Embedding: emb,
	}))

	hits, err := s.SearchFactsKeyword(ctx, memory.SearchFactsParams{
		UID: "u1", AgentID: "agent_1", Query: "python", Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Contains(t, hits[0].Content, "python")
}

// Scenario: DeleteMemoriesByUserAgent 清空 (uid, agent_id) 全部记忆。
func TestMemoryStore_DeleteMemoriesByUserAgent(t *testing.T) {
	c, s := newMemoryDB(t)
	seedMemoryAgent(t, c)
	ctx := context.Background()

	require.NoError(t, s.UpsertContext(ctx, memory.UpsertContextParams{
		UID: "u1", AgentID: "agent_1", MemoryType: memory.ContextTopOfMind, Content: "x",
	}))
	n, err := s.DeleteMemoriesByUserAgent(ctx, "u1", "agent_1")
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	rows, err := s.SelectContext(ctx, "u1", "agent_1", 6)
	require.NoError(t, err)
	require.Empty(t, rows)
}
