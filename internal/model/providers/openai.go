package providers

import "github.com/PheromoneAI/pheromoneai/internal/model"

// NewOpenAIProvider builds the OpenAI provider stub. v0.1 holds the config and
// returns ErrNotImplemented; Phase 6 wraps eino's OpenAI adapter. A custom
// BaseURL makes it compatible with Azure OpenAI or an OpenAI-protocol proxy.
// An empty BaseURL is left empty so the eino adapter uses its own default.
func NewOpenAIProvider(cfg model.ProviderConfig) (model.LLMProvider, error) {
	applyDefaults(&cfg)
	return &stubProvider{cfg: cfg}, nil
}
