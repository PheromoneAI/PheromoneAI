package providers

import "github.com/PheromoneAI/pheromoneai/internal/model"

// qwenDefaultBaseURL is the Alibaba DashScope OpenAI-compatible endpoint.
// Qwen reuses the OpenAI Chat Completions protocol, so QwenProvider delegates
// to NewOpenAIProvider and only pins a different default BaseURL.
const qwenDefaultBaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"

// NewQwenProvider builds the Qwen (Tongyi) provider by delegating to the
// OpenAI provider over DashScope's OpenAI-compatible endpoint. A custom
// team_models.api_base_url still overrides the default.
func NewQwenProvider(cfg model.ProviderConfig) (model.LLMProvider, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = qwenDefaultBaseURL
	}
	return NewOpenAIProvider(cfg)
}
