package providers

import (
	"context"

	"github.com/cloudwego/eino-ext/components/model/openai"

	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// NewEinoOpenAIProvider builds an eino ChatModel backed by eino-ext's OpenAI
// adapter. It replaces the v0.1 stub for the worker execution path: the stub
// still satisfies model.LLMProvider for admin provider-name validation, but the
// worker's adk agent needs a real eino BaseChatModel (with WithTools) to run a
// ReAct loop. A custom BaseURL targets Azure OpenAI or an OpenAI-protocol proxy;
// an empty BaseURL lets eino-ext use its own default.
//
// Temperature/TopP are pointers so 0 is a real value, not "unset"; MaxTokens
// uses MaxCompletionTokens (the non-deprecated field, o1-compatible).
func NewEinoOpenAIProvider(ctx context.Context, cfg model.ProviderConfig) (model.EinoChatModel, error) {
	temp := float32(cfg.DefaultTemperature)
	topP := float32(cfg.DefaultTopP)
	maxTokens := cfg.DefaultMaxTokens
	c := &openai.ChatModelConfig{
		APIKey:              cfg.APIKey,
		BaseURL:             cfg.BaseURL,
		Model:               cfg.ModelName,
		Temperature:         &temp,
		TopP:                &topP,
		MaxCompletionTokens: &maxTokens,
	}
	return openai.NewChatModel(ctx, c)
}
