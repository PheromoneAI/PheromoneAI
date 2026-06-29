package eval

import (
	"testing"
	"time"
)

func summary(pass float64, tokens int64, dur int64, acc float64, judge float64) RunSummary {
	return RunSummary{PassRate: pass, TotalTokens: tokens, DurationMs: dur, ToolAccuracy: acc, JudgeScoreAvg: judge}
}

func TestCompare_NotRecommendedWhenPassRateDrops(t *testing.T) {
	a := summary(0.90, 1000, 5000, 0.8, 0.85)
	b := summary(0.75, 900, 4800, 0.7, 0.80) // B pass_rate 0.75, A 0.90 → drop 0.15 > 0.10
	c := Compare(a, b, nil)
	if c.Suggestion != SuggestionNotRecommended {
		t.Fatalf("suggestion = %q, want not_recommended", c.Suggestion)
	}
	if c.Summary.PassRateDiff != -0.15 {
		t.Fatalf("pass_rate_diff = %v, want -0.15", c.Summary.PassRateDiff)
	}
}

func TestCompare_RecommendedWhenPassRateImproves(t *testing.T) {
	a := summary(0.80, 1000, 5000, 0.8, 0.85)
	b := summary(0.88, 950, 4800, 0.85, 0.88) // B - A = 0.08 > 0.05
	c := Compare(a, b, nil)
	if c.Suggestion != SuggestionRecommended {
		t.Fatalf("suggestion = %q, want recommended_to_switch", c.Suggestion)
	}
}

func TestCompare_RecommendedWhenTokensDropSignificantly(t *testing.T) {
	a := summary(0.80, 1000, 5000, 0.8, 0.85)
	b := summary(0.81, 850, 4800, 0.8, 0.85) // pass_rate flat (0.01), but tokens 850 < 1000*0.9=900
	c := Compare(a, b, nil)
	if c.Suggestion != SuggestionRecommended {
		t.Fatalf("suggestion = %q, want recommended_to_switch (token savings)", c.Suggestion)
	}
}

func TestCompare_NeutralWhenSimilar(t *testing.T) {
	a := summary(0.80, 1000, 5000, 0.8, 0.85)
	b := summary(0.82, 980, 4900, 0.81, 0.85) // B-A=0.02 (<0.05), tokens 980>900 → neutral
	c := Compare(a, b, nil)
	if c.Suggestion != SuggestionNeutral {
		t.Fatalf("suggestion = %q, want neutral", c.Suggestion)
	}
}

func TestCompare_SummaryDiffFields(t *testing.T) {
	a := summary(0.80, 1000, 5000, 0.80, 0.85)
	b := summary(0.85, 900, 4000, 0.90, 0.90)
	c := Compare(a, b, nil)
	if c.Summary.PassRateDiff != 0.05 {
		t.Fatalf("pass_rate_diff = %v, want 0.05", c.Summary.PassRateDiff)
	}
	if c.Summary.TotalTokensDiff != -100 {
		t.Fatalf("total_tokens_diff = %v, want -100", c.Summary.TotalTokensDiff)
	}
	if c.Summary.DurationMsDiff != -1000 {
		t.Fatalf("duration_ms_diff = %v, want -1000", c.Summary.DurationMsDiff)
	}
	if c.Summary.ToolAccuracyDiff != 0.10 {
		t.Fatalf("tool_accuracy_diff = %v, want 0.10", c.Summary.ToolAccuracyDiff)
	}
	if c.Summary.JudgeScoreAvgDiff != 0.05 {
		t.Fatalf("judge_score_avg_diff = %v, want 0.05", c.Summary.JudgeScoreAvgDiff)
	}
}

func TestCompare_CarriesTestCaseDiffs(t *testing.T) {
	a := summary(0.5, 100, 100, 0.5, 0.5)
	b := summary(0.5, 100, 100, 0.5, 0.5)
	cases := []TestCaseDiff{
		{TestIndex: 0, StatusA: "passed", StatusB: "failed", TokensA: 50, TokensB: 60},
		{TestIndex: 1, StatusA: "failed", StatusB: "passed", TokensA: 50, TokensB: 40},
	}
	c := Compare(a, b, cases)
	if len(c.TestCasesDiff) != 2 {
		t.Fatalf("expected 2 test case diffs, got %d", len(c.TestCasesDiff))
	}
	if c.ID == "" {
		t.Fatal("comparison ID should be non-empty")
	}
}

func TestComparisonCache_PutAndGet(t *testing.T) {
	cache := NewComparisonCache(time.Minute)
	c := Compare(summary(0.8, 100, 100, 0.8, 0.8), summary(0.8, 100, 100, 0.8, 0.8), nil)
	cache.Put(c)
	got, ok := cache.Get(c.ID)
	if !ok {
		t.Fatal("cache miss after Put")
	}
	if got.ID != c.ID {
		t.Fatal("cache returned wrong comparison")
	}
}

func TestComparisonCache_Expiry(t *testing.T) {
	cache := NewComparisonCache(10 * time.Millisecond)
	c := Compare(summary(0.8, 100, 100, 0.8, 0.8), summary(0.8, 100, 100, 0.8, 0.8), nil)
	cache.Put(c)
	time.Sleep(30 * time.Millisecond)
	if _, ok := cache.Get(c.ID); ok {
		t.Fatal("cache should expire after ttl")
	}
}

func TestComparisonCache_MissUnknownID(t *testing.T) {
	cache := NewComparisonCache(time.Minute)
	if _, ok := cache.Get("nonexistent"); ok {
		t.Fatal("expected cache miss for unknown id")
	}
}
