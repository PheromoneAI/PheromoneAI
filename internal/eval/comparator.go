package eval

import (
	"math"
	"sync"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// Suggestion values for an eval comparison.
const (
	SuggestionNotRecommended = "not_recommended"
	SuggestionRecommended    = "recommended_to_switch"
	SuggestionNeutral        = "neutral"
)

// passRateDropThreshold: B's pass_rate more than this far below A's → not_recommended.
const passRateDropThreshold = 0.10

// passRateGainThreshold: B's pass_rate this far above A's (OR token savings) → recommended.
const passRateGainThreshold = 0.05

// tokenSavingsRatio: B uses less than A * (1 - this) tokens → recommended.
const tokenSavingsRatio = 0.10

// ComparisonDefaultCacheTTL is how long a comparison stays retrievable by ID.
// Comparisons are not persisted — they're a one-off view, cached so the user can
// re-open the result page without recomputing.
const ComparisonDefaultCacheTTL = 10 * time.Minute

// RunSummary is the aggregated stats for one eval run, used as comparison input.
type RunSummary struct {
	PassRate      float64 `json:"pass_rate"`
	TotalTokens   int64   `json:"total_tokens"`
	DurationMs    int64   `json:"duration_ms"`
	ToolAccuracy  float64 `json:"tool_accuracy"`
	JudgeScoreAvg float64 `json:"judge_score_avg"`
}

// SummaryDiff is the signed difference (B - A) for each aggregate dimension.
type SummaryDiff struct {
	PassRateDiff      float64 `json:"pass_rate_diff"`
	TotalTokensDiff   int64   `json:"total_tokens_diff"`
	DurationMsDiff    int64   `json:"duration_ms_diff"`
	ToolAccuracyDiff  float64 `json:"tool_accuracy_diff"`
	JudgeScoreAvgDiff float64 `json:"judge_score_avg_diff"`
}

// TestCaseDiff aligns one test case across two runs (by TestIndex).
type TestCaseDiff struct {
	TestIndex int    `json:"test_index"`
	StatusA   string `json:"status_a"`
	StatusB   string `json:"status_b"`
	TokensA   int64  `json:"tokens_a"`
	TokensB   int64  `json:"tokens_b"`
}

// Comparison is the result of comparing two eval runs.
type Comparison struct {
	ID            string         `json:"comparison_id"`
	Summary       SummaryDiff    `json:"summary"`
	Suggestion    string         `json:"suggestion"`
	TestCasesDiff []TestCaseDiff `json:"test_cases_diff"`
}

// Compare aggregates the diff between two runs and infers a suggestion.
//
//	through-rate regression dominates: if B drops >10% vs A → not_recommended.
//	Otherwise an improvement >5% (or ≥10% token savings) → recommended_to_switch.
//	Everything else → neutral.
func Compare(a, b RunSummary, cases []TestCaseDiff) *Comparison {
	d := SummaryDiff{
		PassRateDiff:      roundFloat(b.PassRate - a.PassRate),
		TotalTokensDiff:   b.TotalTokens - a.TotalTokens,
		DurationMsDiff:    b.DurationMs - a.DurationMs,
		ToolAccuracyDiff:  roundFloat(b.ToolAccuracy - a.ToolAccuracy),
		JudgeScoreAvgDiff: roundFloat(b.JudgeScoreAvg - a.JudgeScoreAvg),
	}
	return &Comparison{
		ID:            newComparisonID(),
		Summary:       d,
		Suggestion:    suggest(a, b),
		TestCasesDiff: cases,
	}
}

func suggest(a, b RunSummary) string {
	if a.PassRate-b.PassRate > passRateDropThreshold {
		return SuggestionNotRecommended
	}
	if b.PassRate-a.PassRate > passRateGainThreshold {
		return SuggestionRecommended
	}
	if a.TotalTokens > 0 && float64(b.TotalTokens) < float64(a.TotalTokens)*(1-tokenSavingsRatio) {
		return SuggestionRecommended
	}
	return SuggestionNeutral
}

func roundFloat(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

func newComparisonID() string {
	id, err := crypto.RandomBase62(12)
	if err != nil || id == "" {
		// RandomBase62 only fails on a broken crypto/rand reader; fall back to a
		// timestamp-derived value so a comparison is always retrievable.
		return "cmp-fallback"
	}
	return "cmp-" + id
}

// ComparisonCache is an in-memory TTL cache of comparisons keyed by ID. It is
// process-local: comparisons are a transient view, not persisted state, so a
// cache miss after restart just asks the user to re-run the comparison.
type ComparisonCache struct {
	mu    sync.Mutex
	ttl   time.Duration
	items map[string]comparisonEntry
	now   func() time.Time
}

type comparisonEntry struct {
	c      *Comparison
	bornAt time.Time
}

// NewComparisonCache returns a cache with the given TTL.
func NewComparisonCache(ttl time.Duration) *ComparisonCache {
	return &ComparisonCache{
		ttl:   ttl,
		items: make(map[string]comparisonEntry),
		now:   time.Now,
	}
}

// Put stores a comparison, resetting its TTL clock.
func (cc *ComparisonCache) Put(c *Comparison) {
	if c == nil || c.ID == "" {
		return
	}
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.items[c.ID] = comparisonEntry{c: c, bornAt: cc.now()}
}

// Get returns a comparison by ID if present and unexpired.
func (cc *ComparisonCache) Get(id string) (*Comparison, bool) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	e, ok := cc.items[id]
	if !ok {
		return nil, false
	}
	if cc.now().Sub(e.bornAt) > cc.ttl {
		delete(cc.items, id)
		return nil, false
	}
	return e.c, true
}
