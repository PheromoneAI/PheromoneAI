package embeddings

import (
	"context"
	"strings"
)

// BGEEmbedder calls a local BGE-M3 HTTP server exposing an OpenAI-compatible
// /v1/embeddings endpoint (no auth). The base URL is required (e.g.
// http://bge-m3:8080) — there is no default because BGE-M3 is self-hosted.
type BGEEmbedder struct {
	*httpEmbedder
}

// NewBGE builds a BGEEmbedder. base is the server root (required); model
// defaults to "bge-m3" when empty (the server may ignore it).
func NewBGE(base, model string) (*BGEEmbedder, error) {
	if base == "" {
		return nil, errBGEBaseRequired
	}
	if model == "" {
		model = "bge-m3"
	}
	return &BGEEmbedder{
		httpEmbedder: newHTTPEmbedder(
			strings.TrimRight(base, "/")+"/v1/embeddings",
			"", "", // BGE-M3 local server: no auth
			model, nil,
		),
	}, nil
}

// Embed returns one vector.
func (e *BGEEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vs, err := e.post(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return toFloat32(vs)[0], nil
}

// BatchEmbed returns vectors for a batch.
func (e *BGEEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	vs, err := e.post(ctx, texts)
	if err != nil {
		return nil, err
	}
	return toFloat32(vs), nil
}

// Model returns the model name (metric label).
func (e *BGEEmbedder) Model() string { return e.model }

// errBGEBaseRequired signals that the BGE-M3 endpoint was not configured.
var errBGEBaseRequired = bgeErr("bge-m3 base URL is required")

// bgeErr is a distinct error type so callers can errors.As a missing-config
// BGE failure (the worker WARNs and disables fact extraction, not crashes).
type bgeErr string

func (e bgeErr) Error() string { return string(e) }
