package web

import (
	"context"
	"testing"
)

// Scenario: 未配置搜索后端 → 返回空数组（不报错）。
func TestSearch_UnconfiguredReturnsEmpty(t *testing.T) {
	tool := &searchTool{cfg: Config{}}
	res, err := tool.Invoke(context.Background(), map[string]any{"query": "golang", "max_results": 5})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	results, ok := res.([]SearchResult)
	if !ok {
		t.Fatalf("res type = %T, want []SearchResult", res)
	}
	if len(results) != 0 {
		t.Fatalf("len = %d, want 0 (unconfigured backend)", len(results))
	}
}

// Scenario: max_results 缺省为 5。
func TestSearch_DefaultMaxResults(t *testing.T) {
	tool := &searchTool{cfg: Config{}}
	// No max_results key; should not panic and should return empty.
	res, err := tool.Invoke(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.([]SearchResult)) != 0 {
		t.Fatalf("expected empty result")
	}
}
