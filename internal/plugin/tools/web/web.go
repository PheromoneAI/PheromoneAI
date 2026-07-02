// Package web is the built-in "web" ToolGroup: web_search + fetch_url.
//
// v0.1 ships stub tools satisfying plugin.Tool (no eino dependency). fetch_url
// implements real SSRF protection (the security-critical logic) since that is
// pure Go and unit-testable now; web_search returns an empty result + WARN when
// no search backend is configured (the SerpAPI/Bing CSE wiring is v0.2).
package web

import "github.com/PheromoneAI/pheromoneai/internal/plugin"

// Config carries the optional search-backend credentials. v0.1 leaves it empty;
// an empty config makes web_search return [] + a WARN log.
type Config struct {
	// SearchProvider is "serpapi" / "bing" / "google_cse" (v0.2 wiring).
	SearchProvider string
	// APIKey is the backend credential (env-only in prod).
	APIKey string
}

// Group builds the "web" ToolGroup with the two built-in tools.
func Group(cfg Config) plugin.ToolGroup {
	return plugin.ToolGroup{
		Name:        "web",
		Description: "Web access tools: web_search and fetch_url",
		Tools: []plugin.Tool{
			&searchTool{cfg: cfg},
			&fetchTool{cfg: cfg},
		},
	}
}
