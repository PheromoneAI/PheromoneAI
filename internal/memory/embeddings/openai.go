package embeddings

import (
	"context"
	"strings"
)

// openAIDefaultBase is the public OpenAI API root. BaseURL overrides it (e.g.
// an Azure-compatible proxy or a self-hosted gateway).
const openAIDefaultBase = "https://api.openai.com"

// OpenAIEmbedder calls the OpenAI /v1/embeddings endpoint with a Bearer API
// key. It implements memory.Embedder via httpEmbedder.
type OpenAIEmbedder struct {
	*httpEmbedder
}

// NewOpenAI builds an OpenAIEmbedder. base may be empty (defaults to
// api.openai.com); model defaults to text-embedding-3-small when empty.
func NewOpenAI(apiKey, base, model string) *OpenAIEmbedder {
	if base == "" {
		base = openAIDefaultBase
	}
	if model == "" {
		model = "text-embedding-3-small"
	}
	return &OpenAIEmbedder{
		httpEmbedder: newHTTPEmbedder(
			strings.TrimRight(base, "/")+"/v1/embeddings",
			"Authorization", "Bearer "+apiKey,
			model, nil,
		),
	}
}

// Embed returns one vector.
func (e *OpenAIEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vs, err := e.post(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return toFloat32(vs)[0], nil
}

// BatchEmbed returns vectors for a batch (OpenAI accepts an array of inputs).
func (e *OpenAIEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	vs, err := e.post(ctx, texts)
	if err != nil {
		return nil, err
	}
	return toFloat32(vs), nil
}

// Model returns the model name (metric label).
func (e *OpenAIEmbedder) Model() string { return e.model }
