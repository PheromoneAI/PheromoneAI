package memory

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// Memories is the structured result of Retrieve: the 6 context rows (injected
// verbatim) and the top-K facts (after RRF fusion + recency weighting).
type Memories struct {
	Context []Memory
	Facts   []Memory
}

// Retriever injects cross-session memories into an agent's prompt at run start.
// Implemented by the default retriever against a Store + Embedder; tests inject
// a fake.
type Retriever interface {
	// Retrieve loads context (full 6 rows) and facts (hybrid keyword+vector
	// search, RRF-fused, recency-weighted, top-K) for (uid, agent_id). A nil
	// embedder or an embedding error degrades to context-only (facts need vectors).
	Retrieve(ctx context.Context, uid, agentID, queryText string) (*Memories, error)
}

// RetrieverConfig tunes the hybrid fact search. TopK caps the final fact list;
// SearchLimit caps each branch (keyword/vector) feeding the RRF fuser; RRFK is
// the fusion constant (paper default 60).
type RetrieverConfig struct {
	TopK        int
	SearchLimit int32
	RRFK        int
}

// DefaultRetrieverConfig is the spec's tuning: top-10 facts, 30 per branch, k=60.
func DefaultRetrieverConfig() RetrieverConfig {
	return RetrieverConfig{TopK: 10, SearchLimit: 30, RRFK: 60}
}

// defaultRetriever implements Retriever against a Store + Embedder.
type defaultRetriever struct {
	store    Store
	embedder Embedder
	cfg      RetrieverConfig
	now      func() time.Time
}

// NewRetriever builds the default Retriever. embedder may be nil (fact
// retrieval is disabled; only context is returned).
func NewRetriever(store Store, embedder Embedder, cfg RetrieverConfig) Retriever {
	if cfg.TopK <= 0 {
		cfg = DefaultRetrieverConfig()
	}
	return &defaultRetriever{store: store, embedder: embedder, cfg: cfg, now: time.Now}
}

// Retrieve runs the context load and the fact hybrid search concurrently. The
// context branch always runs; the fact branches run only when an embedder is
// configured. An embedder failure degrades to context-only (the run must still
// succeed with whatever memory is available).
func (r *defaultRetriever) Retrieve(ctx context.Context, uid, agentID, queryText string) (*Memories, error) {
	var (
		memories Memories
		facts    []Memory
	)
	g, gctx := errgroup.WithContext(ctx)

	// Context branch: 6 rows, injected verbatim. Always runs.
	g.Go(func() error {
		ctxRows, err := r.store.SelectContext(gctx, uid, agentID, 6)
		if err != nil {
			return err
		}
		memories.Context = ctxRows
		return nil
	})

	// Fact branch: only when an embedder is configured AND a query was provided.
	// A missing embedder is a configured degradation (context-only), not an error.
	if r.embedder != nil && strings.TrimSpace(queryText) != "" {
		g.Go(func() error {
			fs, err := r.fetchFactsHybrid(gctx, uid, agentID, queryText)
			if err != nil {
				// Degrade: return nil so the context branch still wins (a fact
				// search failure must not fail the whole retrieval).
				return nil //nolint:nilerr // intentional degradation
			}
			facts = fs
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}
	memories.Facts = facts
	return &memories, nil
}

// fetchFactsHybrid runs keyword + vector search in parallel, embeds the query,
// RRF-fuses, weights by confidence × recency, and truncates to TopK.
func (r *defaultRetriever) fetchFactsHybrid(ctx context.Context, uid, agentID, queryText string) ([]Memory, error) {
	var (
		keyword []Memory
		vector  []Memory
	)
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		ks, err := r.store.SearchFactsKeyword(gctx, SearchFactsParams{
			UID: uid, AgentID: agentID, Query: queryText, Limit: r.cfg.SearchLimit,
		})
		if err != nil {
			return err
		}
		keyword = ks
		return nil
	})

	g.Go(func() error {
		emb, err := r.embedder.Embed(gctx, queryText)
		if err != nil {
			return err
		}
		vs, err := r.store.SearchFactsVector(gctx, SearchFactsVectorParams{
			UID: uid, AgentID: agentID, Embedding: emb, Limit: r.cfg.SearchLimit,
		})
		if err != nil {
			return err
		}
		vector = vs
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	// If the query failed to embed, the vector branch is empty — fuse keyword only.
	if len(keyword) == 0 && len(vector) == 0 {
		return nil, nil
	}
	ranked := RRFFuse(keyword, vector, r.cfg.RRFK)

	// Weight by confidence × recency and truncate to TopK.
	now := r.now()
	type scored struct {
		m Memory
		w float64
	}
	out := make([]scored, 0, len(ranked))
	for _, f := range ranked {
		w := f.Confidence * RecencyWeight(now, f.LastAccessedAt)
		out = append(out, scored{m: f.Memory, w: w})
	}
	// Stable sort by weighted score descending.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].w > out[j-1].w; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	limit := r.cfg.TopK
	if limit > len(out) {
		limit = len(out)
	}
	result := make([]Memory, 0, limit)
	for i := 0; i < limit; i++ {
		result = append(result, out[i].m)
	}
	return result, nil
}

// RenderPrompt renders memories into a system-prompt section appended to the
// agent SOUL. Context rows are listed by type; facts are bullet-listed. Returns
// the SOUL unchanged when there is nothing to inject.
func RenderPrompt(soul string, m *Memories) string {
	if m == nil || (len(m.Context) == 0 && len(m.Facts) == 0) {
		return soul
	}
	var b strings.Builder
	b.WriteString(soul)
	if soul != "" && !strings.HasSuffix(soul, "\n") {
		b.WriteString("\n\n")
	} else if soul != "" {
		b.WriteString("\n")
	}
	b.WriteString("## Memory\n\n")
	if len(m.Context) > 0 {
		b.WriteString("### Context\n")
		for _, c := range m.Context {
			b.WriteString("- ")
			b.WriteString(c.MemoryType)
			b.WriteString(": ")
			b.WriteString(c.Content)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(m.Facts) > 0 {
		b.WriteString("### Facts\n")
		for _, f := range m.Facts {
			b.WriteString("- ")
			b.WriteString(f.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// ErrNoMemories is returned by Retrieve when no memories exist for (uid,
// agent_id). Callers treat this as "inject nothing" (not an error path).
var ErrNoMemories = errors.New("memory: no memories for user+agent")
