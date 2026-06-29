package embeddings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// embedHandler is an httptest handler that echoes an OpenAI-compatible
// embeddings response: one vector per input, each a fixed-length float64 slice.
// It records the last request body so a test can assert the model + inputs.
func embedHandler(t *testing.T, dim int, got *openAIRequest) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q, want application/json", ct)
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		resp := openAIResponse{Data: make([]struct {
			Embedding []float64 `json:"embedding"`
		}, len(got.Input))}
		for i := range got.Input {
			vec := make([]float64, dim)
			for j := range vec {
				vec[j] = float64(i)*0.1 + float64(j)*0.01 // deterministic, distinct per input
			}
			resp.Data[i].Embedding = vec
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func TestOpenAIEmbedder_Embed(t *testing.T) {
	var got openAIRequest
	srv := httptest.NewServer(embedHandler(t, 1536, &got))
	defer srv.Close()

	e := NewOpenAI("sk-test", srv.URL, "text-embedding-3-small")
	vec, err := e.Embed(context.Background(), "hello")
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vec) != 1536 {
		t.Fatalf("len(vec) = %d, want 1536", len(vec))
	}
	if got.Model != "text-embedding-3-small" {
		t.Errorf("model = %q, want text-embedding-3-small", got.Model)
	}
	if len(got.Input) != 1 || got.Input[0] != "hello" {
		t.Errorf("input = %v, want [hello]", got.Input)
	}
}

func TestOpenAIEmbedder_AuthHeader(t *testing.T) {
	var authSeen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = r.Header.Get("Authorization")
		resp := openAIResponse{Data: []struct {
			Embedding []float64 `json:"embedding"`
		}{{Embedding: []float64{0.1, 0.2}}}}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	e := NewOpenAI("sk-secret", srv.URL, "text-embedding-3-small")
	if _, err := e.Embed(context.Background(), "x"); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if authSeen != "Bearer sk-secret" {
		t.Errorf("Authorization = %q, want Bearer sk-secret", authSeen)
	}
}

func TestOpenAIEmbedder_BatchEmbed(t *testing.T) {
	var got openAIRequest
	srv := httptest.NewServer(embedHandler(t, 4, &got))
	defer srv.Close()

	e := NewOpenAI("k", srv.URL, "m")
	vecs, err := e.BatchEmbed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("BatchEmbed: %v", err)
	}
	if len(vecs) != 3 {
		t.Fatalf("len(vecs) = %d, want 3", len(vecs))
	}
	for i, v := range vecs {
		if len(v) != 4 {
			t.Errorf("vec[%d] len = %d, want 4", i, len(v))
		}
	}
	if len(got.Input) != 3 {
		t.Errorf("batch input len = %d, want 3", len(got.Input))
	}
}

func TestOpenAIEmbedder_DefaultBaseAndModel(t *testing.T) {
	e := NewOpenAI("k", "", "")
	if e.endpoint != "https://api.openai.com/v1/embeddings" {
		t.Errorf("endpoint = %q, want default openai", e.endpoint)
	}
	if e.model != "text-embedding-3-small" {
		t.Errorf("model = %q, want text-embedding-3-small", e.model)
	}
}

func TestOpenAIEmbedder_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("rate limited"))
	}))
	defer srv.Close()

	e := NewOpenAI("k", srv.URL, "m")
	_, err := e.Embed(context.Background(), "x")
	if err == nil {
		t.Fatal("expected error on 429, got nil")
	}
}

func TestBGEEmbedder_Embed(t *testing.T) {
	var got openAIRequest
	srv := httptest.NewServer(embedHandler(t, 1024, &got))
	defer srv.Close()

	e, err := NewBGE(srv.URL, "bge-m3")
	if err != nil {
		t.Fatalf("NewBGE: %v", err)
	}
	vec, err := e.Embed(context.Background(), "你好")
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vec) != 1024 {
		t.Fatalf("len(vec) = %d, want 1024 (BGE-M3 dim)", len(vec))
	}
	if got.Model != "bge-m3" {
		t.Errorf("model = %q, want bge-m3", got.Model)
	}
}

func TestBGEEmbedder_NoAuth(t *testing.T) {
	var authSeen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = r.Header.Get("Authorization")
		resp := openAIResponse{Data: []struct {
			Embedding []float64 `json:"embedding"`
		}{{Embedding: []float64{0.1}}}}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	e, err := NewBGE(srv.URL, "")
	if err != nil {
		t.Fatalf("NewBGE: %v", err)
	}
	if _, err := e.Embed(context.Background(), "x"); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if authSeen != "" {
		t.Errorf("BGE-M3 should send no Authorization, got %q", authSeen)
	}
}

func TestBGEEmbedder_BaseRequired(t *testing.T) {
	if _, err := NewBGE("", ""); err == nil {
		t.Fatal("expected error for empty BGE base URL, got nil")
	}
}
