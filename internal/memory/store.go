// Package memory implements pheromoneai's cross-session memory layer: the second
// tier above eino's per-thread CheckpointStore. A MemoryMiddleware hook
// enqueues a (uid, agent_id) on a Redis Sorted Set debounce queue when a run
// succeeds; a background ExtractorLoop goroutine claims members, calls an LLM
// to extract facts/context into the agent_memories table (pgvector), and a
// Retriever injects memories into the agent SOUL at run start.
//
// The store interface is declared here (consumer-side) and implemented by
// internal/store/pg, mirroring worker.WorkerStore. Memory types deliberately
// omit the embedding column (it is large and irrelevant to callers — only the
// retriever's vector branch and the extractor's UPSERT touch it).
package memory

import (
	"context"
	"time"
)

// Memory is one agent_memories row projected to the fields callers consume.
// Embedding is excluded: handlers return it to the API (must NOT leak vectors),
// and the retriever renders content only. The extractor passes embeddings
// through the Store's UpsertFactParams, not this struct.
type Memory struct {
	ID             int64
	UID            string
	AgentID        string
	MemoryType     string
	FactCategory   *string
	Content        string
	ContentMd5     string
	Confidence     float64
	SourceThreadID *string
	AccessCount    int32
	LastAccessedAt time.Time // zero when NULL
	UpdatedAt      time.Time
}

// ContextType is one of the 6 narrative context sub-types: one row per
// (uid, agent_id, memory_type) with a fixed content_md5='context' token.
const (
	ContextWorkContext        = "work_context"
	ContextPersonalContext    = "personal_context"
	ContextTopOfMind          = "top_of_mind"
	ContextRecentMonths       = "recent_months"
	ContextEarlierContext     = "earlier_context"
	ContextLongTermBackground = "long_term_background"
)

// FactType is the single non-context memory_type. fact_category further
// classifies a fact (preference/knowledge/context/behavior/goal).
const FactType = "fact"

// UpsertContextParams writes one context sub-type row (content_md5 fixed to
// 'context'). SourceThreadID is the run that produced this context.
type UpsertContextParams struct {
	UID            string
	AgentID        string
	MemoryType     string // one of the Context* constants
	Content        string
	SourceThreadID *string
}

// UpsertFactParams writes one fact row. ContentMD5 = md5(content) (caller
// computes, lowercased+stripped). Embedding is the content's vector (may be nil
// if embedding failed — the ON CONFLICT clause preserves a prior vector).
type UpsertFactParams struct {
	UID            string
	AgentID        string
	FactCategory   *string
	Content        string
	ContentMD5     string
	Confidence     float64
	Embedding      []float32
	SourceThreadID *string
}

// SearchFactsParams is the keyword branch input; SearchFactsVectorParams is the
// vector branch input. Limit caps each branch (the RRF fuser merges both).
type SearchFactsParams struct {
	UID     string
	AgentID string
	Query   string
	Limit   int32
}

// SearchFactsVectorParams is the vector branch input. Embedding is the query
// vector (must match the schema's VECTOR(1536) dimension).
type SearchFactsVectorParams struct {
	UID       string
	AgentID   string
	Embedding []float32
	Limit     int32
}

// Store is the persistence surface the memory subsystem needs, declared here
// (consumer-side) and implemented by internal/store/pg. It is separate from
// run.Store / worker.WorkerStore because it owns the agent_memories table.
type Store interface {
	// UpsertContext writes/rewrites one context sub-type row.
	UpsertContext(ctx context.Context, p UpsertContextParams) error
	// UpsertFact writes a fact row (content_md5 dedup; GREATEST confidence on
	// conflict). Embedding may be nil.
	UpsertFact(ctx context.Context, p UpsertFactParams) error
	// UpdateFactConfidence bumps an existing fact's confidence (LLM
	// update_existing path). Returns rows affected (0 = id gone).
	UpdateFactConfidence(ctx context.Context, id int64, confidence float64) (int64, error)
	// SelectRecentMemories returns the most-recently-updated memories for the
	// extraction Prompt's dedup reference.
	SelectRecentMemories(ctx context.Context, uid, agentID string, limit int32) ([]Memory, error)
	// SelectContext returns the 6 context sub-type rows for injection.
	SelectContext(ctx context.Context, uid, agentID string, limit int32) ([]Memory, error)
	// SearchFactsKeyword is the keyword (full-text) branch of hybrid search.
	SearchFactsKeyword(ctx context.Context, p SearchFactsParams) ([]Memory, error)
	// SearchFactsVector is the pgvector cosine branch of hybrid search.
	SearchFactsVector(ctx context.Context, p SearchFactsVectorParams) ([]Memory, error)
	// DeleteMemoriesByUserAgent clears all memories for (uid, agent_id). Returns
	// rows deleted (audit log).
	DeleteMemoriesByUserAgent(ctx context.Context, uid, agentID string) (int64, error)
}
