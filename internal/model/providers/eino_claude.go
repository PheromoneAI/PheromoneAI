package providers

import (
	"context"

	"github.com/cloudwego/eino-ext/components/model/claude"

	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// NewEinoClaudeProvider builds an eino ChatModel backed by eino-ext's Claude
// adapter (the eino-ext package is named "claude", not "anthropic"). It
// replaces the v0.1 stub for the worker execution path. Claude's MaxTokens is a
// plain int (required, not optional) and BaseURL is a *string; Temperature is a
// *float32. The default https://api.anthropic.com BaseURL is applied when
// team_models.api_base_url is empty. The adapter supports Claude thinking via
// the eino reasoning-effort plumbing (a later proposal surfaces this in the
// Agent config).
func NewEinoClaudeProvider(ctx context.Context, cfg model.ProviderConfig) (model.EinoChatModel, error) {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = anthropicDefaultBaseURL
	}
	temp := float32(cfg.DefaultTemperature)
	c := &claude.Config{
		APIKey:      cfg.APIKey,
		BaseURL:     &baseURL,
		Model:       cfg.ModelName,
		MaxTokens:   cfg.DefaultMaxTokens,
		Temperature: &temp,
	}
	return claude.NewChatModel(ctx, c)
}
