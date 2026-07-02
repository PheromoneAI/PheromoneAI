package pg

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// Compile-time check: MemoryStore satisfies memory.Store.
var _ memory.Store = (*MemoryStore)(nil)

// MemoryStore implements memory.Store against the agent_memories table. The
// pgvector.Vector construction lives here so the memory package stays free of
// the pgvector import (callers pass plain []float32).
type MemoryStore struct {
	q *gen.Queries
}

// NewMemoryStore builds a MemoryStore over the given pool.
func NewMemoryStore(pool *pgxpool.Pool) *MemoryStore {
	return &MemoryStore{q: gen.New(pool)}
}

// UpsertContext writes/rewrites one context sub-type row.
func (s *MemoryStore) UpsertContext(ctx context.Context, p memory.UpsertContextParams) error {
	return s.q.UpsertContext(ctx, gen.UpsertContextParams{
		Uid:            p.UID,
		AgentID:        p.AgentID,
		MemoryType:     p.MemoryType,
		Content:        p.Content,
		SourceThreadID: p.SourceThreadID,
	})
}

// UpsertFact writes a fact row. The []float32 embedding is converted to a
// pgvector.Vector (nil slice → nil vector, preserving any prior embedding on
// conflict via the ON CONFLICT COALESCE clause).
func (s *MemoryStore) UpsertFact(ctx context.Context, p memory.UpsertFactParams) error {
	var emb *pgvector.Vector
	if p.Embedding != nil {
		v := pgvector.NewVector(p.Embedding)
		emb = &v
	}
	return s.q.UpsertFact(ctx, gen.UpsertFactParams{
		Uid:            p.UID,
		AgentID:        p.AgentID,
		FactCategory:   p.FactCategory,
		Content:        p.Content,
		ContentMd5:     p.ContentMD5,
		Confidence:     p.Confidence,
		Embedding:      emb,
		SourceThreadID: p.SourceThreadID,
	})
}

// UpdateFactConfidence bumps an existing fact's confidence.
func (s *MemoryStore) UpdateFactConfidence(ctx context.Context, id int64, confidence float64) (int64, error) {
	return s.q.UpdateFactConfidence(ctx, gen.UpdateFactConfidenceParams{
		ID:         id,
		Confidence: confidence,
	})
}

// SelectRecentMemories returns the most-recently-updated memories (extraction
// Prompt dedup reference).
func (s *MemoryStore) SelectRecentMemories(ctx context.Context, uid, agentID string, limit int32) ([]memory.Memory, error) {
	rows, err := s.q.SelectRecentMemoriesByUserAgent(ctx, gen.SelectRecentMemoriesByUserAgentParams{
		Uid:     uid,
		AgentID: agentID,
		Limit:   limit,
	})
	if err != nil {
		return nil, err
	}
	return toMemories(rows), nil
}

// SelectContext returns the 6 context sub-type rows for injection.
func (s *MemoryStore) SelectContext(ctx context.Context, uid, agentID string, limit int32) ([]memory.Memory, error) {
	rows, err := s.q.SelectContextByUserAgent(ctx, gen.SelectContextByUserAgentParams{
		Uid:     uid,
		AgentID: agentID,
		Limit:   limit,
	})
	if err != nil {
		return nil, err
	}
	return toMemories(rows), nil
}

// SearchFactsKeyword is the keyword (full-text) branch of hybrid search.
func (s *MemoryStore) SearchFactsKeyword(ctx context.Context, p memory.SearchFactsParams) ([]memory.Memory, error) {
	rows, err := s.q.SearchFactsKeyword(ctx, gen.SearchFactsKeywordParams{
		Uid:            p.UID,
		AgentID:        p.AgentID,
		PlaintoTsquery: p.Query,
		Limit:          p.Limit,
	})
	if err != nil {
		return nil, err
	}
	return toMemories(rows), nil
}

// SearchFactsVector is the pgvector cosine branch of hybrid search.
func (s *MemoryStore) SearchFactsVector(ctx context.Context, p memory.SearchFactsVectorParams) ([]memory.Memory, error) {
	if p.Embedding == nil {
		return nil, nil
	}
	v := pgvector.NewVector(p.Embedding)
	rows, err := s.q.SearchFactsVector(ctx, gen.SearchFactsVectorParams{
		Uid:       p.UID,
		AgentID:   p.AgentID,
		Embedding: &v,
		Limit:     p.Limit,
	})
	if err != nil {
		return nil, err
	}
	return toMemories(rows), nil
}

// DeleteMemoriesByUserAgent clears all memories for (uid, agent_id).
func (s *MemoryStore) DeleteMemoriesByUserAgent(ctx context.Context, uid, agentID string) (int64, error) {
	return s.q.DeleteMemoriesByUserAgent(ctx, gen.DeleteMemoriesByUserAgentParams{
		Uid:     uid,
		AgentID: agentID,
	})
}

// toMemories maps the sqlc row to the embedding-free domain Memory. NULL
// timestamps project to the zero time (pgtype.Timestamptz.Time is zero when
// Valid is false).
func toMemories(rows []gen.AgentMemory) []memory.Memory {
	out := make([]memory.Memory, 0, len(rows))
	for _, r := range rows {
		out = append(out, memory.Memory{
			ID:             r.ID,
			UID:            r.Uid,
			AgentID:        r.AgentID,
			MemoryType:     r.MemoryType,
			FactCategory:   r.FactCategory,
			Content:        r.Content,
			ContentMd5:     r.ContentMd5,
			Confidence:     r.Confidence,
			SourceThreadID: r.SourceThreadID,
			AccessCount:    r.AccessCount,
			LastAccessedAt: r.LastAccessedAt.Time,
			UpdatedAt:      r.UpdatedAt.Time,
		})
	}
	return out
}
