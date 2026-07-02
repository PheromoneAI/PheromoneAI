// Package providers holds the built-in LLMProvider implementations. v0.1 ships
// stubs that satisfy the model.LLMProvider interface with ErrNotImplemented;
// Phase 6 (add-worker-with-eino) replaces them with eino-backed adapters that
// also satisfy eino's model.BaseChatModel so they can feed adk.ChatModelAgent.
//
// The stubs are real Go types with working construction and config handling —
// only the network Chat/ChatStream calls are deferred. This lets the registry,
// factory wiring, and LoadModel loader be built and tested now.
package providers

import (
	"context"

	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// stubProvider is the shared v0.1 implementation: it holds the resolved config
// and returns ErrNotImplemented for chat calls. Each named provider embeds it
// (or reuses NewOpenAIProvider for Qwen) and may carry provider-specific fields
// later (e.g. Anthropic thinking params).
type stubProvider struct {
	cfg model.ProviderConfig
}

// Chat satisfies model.LLMProvider. Not implemented in v0.1.
func (s *stubProvider) Chat(_ context.Context, _ *model.ChatRequest) (*model.ChatResponse, error) {
	return nil, model.ErrNotImplemented
}

// ChatStream satisfies model.LLMProvider. Not implemented in v0.1.
func (s *stubProvider) ChatStream(_ context.Context, _ *model.ChatRequest) (<-chan *model.TokenEvent, error) {
	return nil, model.ErrNotImplemented
}

// applyDefaults fills zero-value config fields with the team_models column
// defaults so a downstream eino adapter never sees a zero max_tokens /
// temperature. Called by every factory.
func applyDefaults(cfg *model.ProviderConfig) {
	if cfg.DefaultMaxTokens == 0 {
		cfg.DefaultMaxTokens = model.DefaultMaxTokens
	}
	if cfg.DefaultTemperature == 0 {
		cfg.DefaultTemperature = model.DefaultTemperature
	}
	if cfg.DefaultTopP == 0 {
		cfg.DefaultTopP = model.DefaultTopP
	}
}

// Anthropic default base URL (overridable via team_models.api_base_url).
const anthropicDefaultBaseURL = "https://api.anthropic.com"
