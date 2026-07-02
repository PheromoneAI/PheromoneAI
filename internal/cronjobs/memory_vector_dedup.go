package cronjobs

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// memoryVectorDedupTask scans each (uid, agent_id) fact group and removes
// near-duplicates: for every pair whose cosine similarity exceeds the threshold,
// the lower-confidence fact is deleted (ties broken by larger id, deterministically).
// Bounded O(n²) per group; memory_retention keeps each group under max_per_user_agent
// (~100) so this is ~10000 comparisons/group ≈ <100ms. Idempotent.
func memoryVectorDedupTask(ctx context.Context, store Store, cfg config.CronjobsConfig, metrics *Metrics) error {
	groups, err := store.SelectDistinctFactUserAgent(ctx)
	if err != nil {
		return fmt.Errorf("select fact groups for dedup: %w", err)
	}
	threshold := cfg.MemoryVectorDedupThreshold
	var totalRemoved int
	for _, g := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		facts, err := store.SelectFactPairsForDedup(ctx, g.UID, g.AgentID)
		if err != nil {
			return fmt.Errorf("select facts for dedup (%s/%s): %w", g.UID, g.AgentID, err)
		}
		removed := dedupGroup(ctx, store, facts, threshold)
		totalRemoved += removed
	}
	if totalRemoved > 0 {
		metrics.MemoryDedupRemoved(totalRemoved)
		slog.Info("memory_vector_dedup complete", "removed", totalRemoved)
	}
	return nil
}

// dedupGroup removes near-duplicate facts within one group. For each pair (i, j)
// with i < j by id, if cosine similarity > threshold, the lower-confidence one
// is deleted (ties → delete the larger id). A deleted fact is skipped as a
// candidate for later pairs. Returns the number deleted.
func dedupGroup(ctx context.Context, store Store, facts []FactPair, threshold float64) int {
	deleted := make(map[int64]bool, len(facts))
	var removed int
	for i := 0; i < len(facts); i++ {
		if deleted[facts[i].ID] {
			continue
		}
		for j := i + 1; j < len(facts); j++ {
			if deleted[facts[j].ID] {
				continue
			}
			sim := cosineSimilarity(facts[i].Embedding.Slice(), facts[j].Embedding.Slice())
			if sim <= threshold {
				continue
			}
			// Keep the higher-confidence fact; tie → keep the smaller id.
			var dropID int64
			if facts[i].Confidence > facts[j].Confidence {
				dropID = facts[j].ID
			} else if facts[i].Confidence < facts[j].Confidence {
				dropID = facts[i].ID
			} else {
				dropID = facts[j].ID // j > i, drop larger id
			}
			if err := store.DeleteMemory(ctx, dropID); err != nil {
				slog.Warn("memory_vector_dedup delete failed", "id", dropID, "error", err)
				continue
			}
			deleted[dropID] = true
			removed++
		}
	}
	return removed
}

// cosineSimilarity returns the cosine similarity between two equal-length float
// vectors (1 = identical, 0 = orthogonal). Zero-norm vectors return 0 (avoid
// divide-by-zero); mismatched lengths return 0 (defensive; embeddings are
// schema-locked to VECTOR(1536)).
func cosineSimilarity(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		ai := float64(a[i])
		bi := float64(b[i])
		dot += ai * bi
		na += ai * ai
		nb += bi * bi
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
