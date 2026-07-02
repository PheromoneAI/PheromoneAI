package providers

import (
	"context"

	"github.com/cloudwego/eino-ext/components/model/qwen"

	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// NewEinoQwenProvider builds an eino ChatModel backed by eino-ext's Qwen
// adapter. Qwen (Alibaba DashScope) speaks the OpenAI-compatible protocol, so
// eino-ext's qwen adapter mirrors the openai one; the DashScope BaseURL default
// is applied when team_models.api_base_url is empty. See NewEinoOpenAIProvider
// for the stub→eino rationale.
func NewEinoQwenProvider(ctx context.Context, cfg model.ProviderConfig) (model.EinoChatModel, error) {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = qwenDefaultBaseURL
	}
	temp := float32(cfg.DefaultTemperature)
	topP := float32(cfg.DefaultTopP)
	maxTokens := cfg.DefaultMaxTokens
	c := &qwen.ChatModelConfig{
		APIKey:      cfg.APIKey,
		BaseURL:     baseURL,
		Model:       cfg.ModelName,
		Temperature: &temp,
		TopP:        &topP,
		MaxTokens:   &maxTokens,
	}
	return qwen.NewChatModel(ctx, c)
}
