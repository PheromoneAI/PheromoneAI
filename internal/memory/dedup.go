package memory

import (
	"math"
	"sort"
	"time"
)

// RankedFact is a Memory with its computed RRF score (set by RRFFuse) so the
// retriever can weight by confidence × recency after fusing.
type RankedFact struct {
	Memory
	rrfScore float64
}

// FactWithVector pairs a fact with its embedding for the vector-similarity
// dedup pass (the Phase 10 cronjob's DeduplicateByVectorSimilarity).
type FactWithVector struct {
	ID         int64
	Confidence float64
	Embedding  []float32
}

// RRFFuse merges the keyword and vector fact branches with Reciprocal Rank
// Fusion: score = sum(1/(k + rank_in_each_search)). k=60 (paper default). RRF
// is rank-based, so it is robust to the very different score scales of ts_rank
// and cosine distance. Returns facts sorted by RRF score descending; a fact
// appearing in only one branch contributes one term.
func RRFFuse(keyword, vector []Memory, k int) []RankedFact {
	if k <= 0 {
		k = 60
	}
	scores := map[int64]float64{}
	byID := map[int64]Memory{}

	add := func(branch []Memory) {
		for rank, m := range branch {
			scores[m.ID] += 1.0 / float64(k+rank+1) // rank is 0-based, +1 → 1-indexed
			byID[m.ID] = m
		}
	}
	add(keyword)
	add(vector)

	out := make([]RankedFact, 0, len(scores))
	for id, s := range scores {
		out = append(out, RankedFact{Memory: byID[id], rrfScore: s})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].rrfScore != out[j].rrfScore {
			return out[i].rrfScore > out[j].rrfScore
		}
		return out[i].ID < out[j].ID // stable tiebreak
	})
	return out
}

// RecencyWeight is the time-decay multiplier applied after RRF: a fact accessed
// recently weighs more. weight = 1/(1 + days_since_last_accessed × 0.01), so a
// fact accessed today is 1.0, ~30 days ago ~0.77, ~90 days ago ~0.53. A
// zero-value lastAccessedAt (never accessed) returns 1.0 — new facts are not
// penalized for lacking an access record.
func RecencyWeight(now, lastAccessed time.Time) float64 {
	if lastAccessed.IsZero() {
		return 1.0
	}
	days := now.Sub(lastAccessed).Hours() / 24
	return 1.0 / (1.0 + days*0.01)
}

// DeduplicateByVectorSimilarity is the second dedup layer (Phase 10 cronjob):
// for each (uid, agent_id)'s facts, drop a fact whose cosine similarity to a
// higher-confidence fact exceeds the threshold. The higher-confidence fact is
// kept. O(n²) is acceptable at v0.1 fact volume (<200 per the design); the
// cronjob runs daily off the hot path.
//
// facts must be sorted by confidence descending by the caller — this function
// keeps the first (highest-confidence) of any near-dup cluster.
func DeduplicateByVectorSimilarity(facts []FactWithVector, threshold float64) []FactWithVector {
	if len(facts) == 0 {
		return facts
	}
	// Sort by confidence descending so the keeper of a dup cluster is the
	// highest-confidence one.
	sorted := make([]FactWithVector, len(facts))
	copy(sorted, facts)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Confidence > sorted[j].Confidence
	})

	kept := make([]FactWithVector, 0, len(sorted))
	for _, f := range sorted {
		dup := false
		for _, k := range kept {
			if cosineSimilarity(f.Embedding, k.Embedding) > threshold {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, f)
		}
	}
	return kept
}

// cosineSimilarity is the dot product divided by the product of norms. Returns
// 0 for zero vectors (avoids div-by-zero; a zero vector is not "similar" to
// anything).
func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		af, bf := float64(a[i]), float64(b[i])
		dot += af * bf
		na += af * af
		nb += bf * bf
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
