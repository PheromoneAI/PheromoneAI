package memory

import (
	"context"
	"testing"
)

func TestContentMD5_StableAndNormalized(t *testing.T) {
	// Same content → same md5; whitespace + case normalized.
	a := ContentMD5("  Hello World  ")
	b := ContentMD5("hello world")
	c := ContentMD5("HELLO WORLD")
	if a != b || b != c {
		t.Errorf("ContentMD5 should be case/whitespace normalized: a=%s b=%s c=%s", a, b, c)
	}
	if a == "" {
		t.Error("ContentMD5 returned empty")
	}
}

func TestContentMD5_Distinct(t *testing.T) {
	if ContentMD5("foo") == ContentMD5("bar") {
		t.Error("distinct content must hash differently")
	}
}

func TestNewEmbedder_Dispatch(t *testing.T) {
	cases := []struct {
		provider string
		wantErr  bool
	}{
		{"openai", false},
		{"", false}, // default → openai
		{"OPENAI", false},
		{"bge_m3", false},
		{"bge-m3", false},
		{"cohere", true},
	}
	for _, c := range cases {
		e, err := NewEmbedder(EmbeddingConfig{Provider: c.provider, APIKey: "k", BaseURL: "http://x"})
		if c.wantErr {
			if err == nil {
				t.Errorf("provider %q: expected error, got nil", c.provider)
			}
			continue
		}
		if err != nil {
			t.Errorf("provider %q: unexpected error: %v", c.provider, err)
		}
		if e == nil {
			t.Errorf("provider %q: nil embedder", c.provider)
		}
	}
}

// fakeEmbedder records its calls for cache-hit verification.
type fakeEmbedder struct {
	calls   int
	model   string
	vectors [][]float32
	err     error
}

func (f *fakeEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if len(f.vectors) > 0 {
		return f.vectors[0], nil
	}
	return []float32{0.1, 0.2, 0.3}, nil
}

func (f *fakeEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(i)}
	}
	return out, nil
}

func (f *fakeEmbedder) Model() string { return f.model }
