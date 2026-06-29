package web

import (
	"context"
	"log/slog"
)

// SearchResult is one hit from web_search.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// defaultMaxResults caps the result count when the caller omits max_results.
const defaultMaxResults = 5

type searchTool struct {
	cfg Config
}

func (t *searchTool) Name() string { return "web_search" }
func (t *searchTool) Description() string {
	return "Search the web. Args: query (string), max_results (int, default 5)."
}

// Invoke runs web_search. With no backend configured (v0.1 default) it returns
// an empty result slice and a WARN log so the Agent sees "no results" rather
// than a hard failure. The SerpAPI/Bing/Google CSE wiring lands in v0.2.
func (t *searchTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	query, _ := args["query"].(string)
	max := defaultMaxResults
	if v, ok := args["max_results"]; ok {
		if f, ok := toInt(v); ok && f > 0 {
			max = f
		}
	}

	if t.cfg.SearchProvider == "" || t.cfg.APIKey == "" {
		slog.Warn("web_search invoked without a configured search backend; returning empty results",
			"query", query, "provider", t.cfg.SearchProvider)
		return []SearchResult{}, nil
	}

	// v0.2: dispatch to SerpAPI / Bing CSE / Google CSE by provider. Until then
	// the configured-but-unimplemented path also returns empty + WARN so the
	// Agent degrades gracefully.
	slog.Warn("web_search backend configured but not yet implemented in v0.1",
		"query", query, "provider", t.cfg.SearchProvider)
	_ = max
	return []SearchResult{}, nil
}

// toInt coerces a numeric arg (json numbers decode as float64) to int.
func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	}
	return 0, false
}
