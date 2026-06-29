// Package embeddings provides concrete Embedder implementations for the memory
// subsystem. Both providers speak an OpenAI-compatible /embeddings JSON shape
// (request {"model","input":[...]}, response {"data":[{"embedding":[...]}]}),
// which the local BGE-M3 HTTP server also exposes. This keeps the two providers
// behind one HTTP helper so they are uniformly testable with httptest.
package embeddings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// openAIRequest is the OpenAI-compatible embeddings request body.
type openAIRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

// openAIResponse is the OpenAI-compatible embeddings response body. Each Data
// element carries one vector (float64 from JSON — converted to float32 by the
// caller to match pgvector.Vector).
type openAIResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
}

// httpEmbedder is the shared HTTP-backed Embedder. endpoint is the full URL
// (e.g. https://api.openai.com/v1/embeddings or http://bge-m3:8080/v1/embeddings);
// authHeader/authValue are sent when non-empty (OpenAI: Bearer <key>; BGE-M3:
// usually none). model is the model name (also the metric label).
type httpEmbedder struct {
	endpoint   string
	authHeader string
	authValue  string
	model      string
	client     *http.Client
}

// newHTTPEmbedder builds the shared embedder. The client defaults to a 30s
// http.Client when nil (tests inject a short-timeout client).
func newHTTPEmbedder(endpoint, authHeader, authValue, model string, client *http.Client) *httpEmbedder {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &httpEmbedder{
		endpoint:   endpoint,
		authHeader: authHeader,
		authValue:  authValue,
		model:      model,
		client:     client,
	}
}

// post sends the batch and returns the float64 vectors (one per input text).
func (e *httpEmbedder) post(ctx context.Context, texts []string) ([][]float64, error) {
	body, err := json.Marshal(openAIRequest{Model: e.model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("marshal embedding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if e.authHeader != "" && e.authValue != "" {
		req.Header.Set(e.authHeader, e.authValue)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("embedding API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out openAIResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("embedding API returned %d vectors for %d inputs", len(out.Data), len(texts))
	}
	res := make([][]float64, len(out.Data))
	for i, d := range out.Data {
		res[i] = d.Embedding
	}
	return res, nil
}

// toFloat32 converts a batch of float64 vectors to float32 (pgvector.Vector is
// []float32). JSON numbers decode to float64; the cast loses precision that
// embedding models do not produce (they emit ~6 significant digits).
func toFloat32(vectors [][]float64) [][]float32 {
	out := make([][]float32, len(vectors))
	for i, v := range vectors {
		row := make([]float32, len(v))
		for j, f := range v {
			row[j] = float32(f)
		}
		out[i] = row
	}
	return out
}
