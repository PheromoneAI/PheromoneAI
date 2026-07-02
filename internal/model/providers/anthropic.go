package providers

import "github.com/PheromoneAI/pheromoneai/internal/model"

// NewAnthropicProvider builds the Anthropic (Claude) provider stub. v0.1 holds
// the config and returns ErrNotImplemented; Phase 6 wraps eino's Anthropic
// adapter (which supports Claude thinking). The default BaseURL is
// https://api.anthropic.com unless team_models.api_base_url overrides it.
func NewAnthropicProvider(cfg model.ProviderConfig) (model.LLMProvider, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = anthropicDefaultBaseURL
	}
	applyDefaults(&cfg)
	return &stubProvider{cfg: cfg}, nil
}
