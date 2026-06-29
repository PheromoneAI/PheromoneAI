package memory

import (
	"math"
	"testing"
	"time"
)

// Scenario: RRF 融合 — score = sum(1/(k+rank)), k=60。不依赖具体 score 大小，只看排名。
func TestRRFFuse(t *testing.T) {
	keyword := []Memory{
		{ID: 1, Content: "A"}, // rank 1
		{ID: 2, Content: "B"}, // rank 2
		{ID: 3, Content: "C"}, // rank 3
	}
	vector := []Memory{
		{ID: 2, Content: "B"},  // rank 1
		{ID: 1, Content: "A"},  // rank 2
		{ID: 10, Content: "Z"}, // rank 3 (keyword-absent)
	}
	const k = 60
	fused := RRFFuse(keyword, vector, k)

	// A: 1/61 (kw rank1) + 1/62 (vec rank2) = ~0.0323
	// B: 1/62 (kw rank2) + 1/61 (vec rank1) = ~0.0323
	// Z: 1/63 (vec rank3) = ~0.0159
	// C: 1/63 (kw rank3) = ~0.0159
	// A and B tie at the top; both must rank above Z and C.
	if len(fused) != 4 {
		t.Fatalf("len(fused) = %d, want 4", len(fused))
	}
	// The two top docs (A,B) have equal RRF; either order is fine — just assert
	// the result is sorted descending.
	if fused[0].rrfScore < fused[len(fused)-1].rrfScore {
		t.Error("RRF results must be sorted descending")
	}
	// Verify the explicit score for doc A (id=1): 1/61 + 1/62.
	wantA := 1.0/61 + 1.0/62
	var gotA float64
	for _, f := range fused {
		if f.ID == 1 {
			gotA = f.rrfScore
		}
	}
	if math.Abs(gotA-wantA) > 1e-9 {
		t.Errorf("doc A rrf = %v, want %v", gotA, wantA)
	}
}

// Scenario: recency_weight = 1/(1+days*0.01)。0天=1.0，30天≈0.77，90天≈0.53。
func TestRecencyWeight(t *testing.T) {
	now := time.Unix(0, 0)
	cases := []struct {
		days float64
		want float64
	}{
		{0, 1.0},
		{7, 1.0 / (1 + 7*0.01)},   // ~0.935
		{30, 1.0 / (1 + 30*0.01)}, // ~0.769
		{90, 1.0 / (1 + 90*0.01)}, // ~0.526
	}
	for _, c := range cases {
		lastAccessed := now.AddDate(0, 0, -int(c.days))
		got := RecencyWeight(now, lastAccessed)
		if math.Abs(got-c.want) > 1e-9 {
			t.Errorf("RecencyWeight(days=%v) = %v, want %v", c.days, got, c.want)
		}
	}
}

// Scenario: 零值 last_accessed_at（从未访问）→ recency_weight 退化为 1.0（不惩罚新记忆）。
func TestRecencyWeight_NeverAccessed(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	got := RecencyWeight(now, time.Time{})
	if got != 1.0 {
		t.Errorf("RecencyWeight(never accessed) = %v, want 1.0", got)
	}
}

// Scenario: 向量相似度去重 — cosine > 0.95 的 fact 对保留高 confidence 的。
func TestDeduplicateByVectorSimilarity(t *testing.T) {
	facts := []FactWithVector{
		{ID: 1, Confidence: 0.9, Embedding: []float32{1, 0, 0}},
		{ID: 2, Confidence: 0.7, Embedding: []float32{0.99, 0.01, 0}}, // ~cosine 0.9999 → dup of 1
		{ID: 3, Confidence: 0.5, Embedding: []float32{0, 1, 0}},       // orthogonal, keep
	}
	keep := DeduplicateByVectorSimilarity(facts, 0.95)
	// ID 2 is a near-dup of ID 1; the lower-confidence one (2) is dropped.
	ids := map[int64]bool{}
	for _, f := range keep {
		ids[f.ID] = true
	}
	if ids[1] != true || ids[3] != true {
		t.Errorf("expected to keep IDs 1 and 3, got %v", ids)
	}
	if ids[2] {
		t.Errorf("expected to drop near-dup ID 2 (lower confidence), kept it")
	}
}

// Scenario: 阈值以下的相似度不去重。
func TestDeduplicateByVectorSimilarity_BelowThreshold(t *testing.T) {
	facts := []FactWithVector{
		{ID: 1, Confidence: 0.9, Embedding: []float32{1, 0}},
		{ID: 2, Confidence: 0.5, Embedding: []float32{0.9, 0.4}}, // cosine ~0.914 < 0.95
	}
	keep := DeduplicateByVectorSimilarity(facts, 0.95)
	if len(keep) != 2 {
		t.Errorf("expected both kept (below threshold), got %d", len(keep))
	}
}
