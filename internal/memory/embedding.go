package memory

import (
	"context"
	"crypto/md5" // #nosec G501 -- md5 is a dedup key, not a cryptographic primitive
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/PheromoneAI/pheromoneai/internal/memory/embeddings"
)

// Embedder vectorizes text into float32 slices matching the schema's
// VECTOR(1536) column. Implementations live in internal/memory/embeddings.
// The interface is deliberately standalone (not eino's embedding.Embedder,
// which returns [][]float64 and is callback-context aware) so a provider can
// be faked in unit tests without an eino runtime.
type Embedder interface {
	// Embed returns the vector for one text.
	Embed(ctx context.Context, text string) ([]float32, error)
	// BatchEmbed returns vectors for multiple texts in one call (providers that
	// support batch APIs use it; others loop Embed).
	BatchEmbed(ctx context.Context, texts []string) ([][]float32, error)
	// Model returns the model name (for the memory_embedding_calls_total label).
	Model() string
}

// EmbeddingConfig selects an embedding provider. APIKey is OpenAI-only (BGE-M3
// is a local HTTP service with no auth). BaseURL overrides the provider default
// (OpenAI: empty = api.openai.com; BGE-M3: the local endpoint). Dimensions is
// validated against the schema's VECTOR(1536) at startup (config.validateMemory).
type EmbeddingConfig struct {
	Provider   string // "openai" / "bge_m3"
	APIKey     string
	BaseURL    string
	Model      string // e.g. "text-embedding-3-small"
	Dimensions int
}

// ErrEmbeddingUnsupported signals an unknown provider name.
var ErrEmbeddingUnsupported = errors.New("memory: unsupported embedding provider")

// NewEmbedder builds the configured Embedder. Returns ErrEmbeddingUnsupported
// for an unknown provider. The returned Embedder is unwrapped (no cache); wrap
// with WithCache to add the Redis embedding cache.
func NewEmbedder(cfg EmbeddingConfig) (Embedder, error) {
	switch strings.ToLower(cfg.Provider) {
	case "", "openai":
		return embeddings.NewOpenAI(cfg.APIKey, cfg.BaseURL, cfg.Model), nil
	case "bge_m3", "bge-m3":
		return embeddings.NewBGE(cfg.BaseURL, cfg.Model)
	default:
		return nil, fmt.Errorf("%w: %s", ErrEmbeddingUnsupported, cfg.Provider)
	}
}

// ContentMD5 is the dedup key for fact content and the Redis embedding-cache
// key. It matches the spec: md5 of the lowercased, whitespace-stripped content.
// Exported because both the extractor (agent_memories.content_md5 column) and
// the cached embedder (Redis key) use it.
func ContentMD5(text string) string {
	stripped := strings.ToLower(strings.TrimSpace(text))
	sum := md5.Sum([]byte(stripped)) // #nosec G401 -- dedup key, not crypto
	return hex.EncodeToString(sum[:])
}

// cachedEmbedder wraps an Embedder with a Redis-backed cache (key
// embed:{content_md5}, value JSON []float32, TTL 7 days). A cache hit skips the
// provider call entirely. The cache is best-effort: a Redis error falls through
// to the underlying Embedder (embedding is not a critical path — a recompute is
// cheap and correct).
type cachedEmbedder struct {
	inner Embedder
	rdb   *redis.Client
	ttl   time.Duration
}

// WithCache wraps inner with a Redis embedding cache. rdb may be nil (cache
// disabled — every call hits the provider).
func WithCache(inner Embedder, rdb *redis.Client) Embedder {
	if rdb == nil {
		return inner
	}
	return &cachedEmbedder{inner: inner, rdb: rdb, ttl: 7 * 24 * time.Hour}
}

// Embed returns the cached vector if present, else calls the provider and
// stores the result. Redis errors are logged-and-degraded (never fail the run).
func (c *cachedEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	key := "embed:" + ContentMD5(text)
	if v, err := c.rdb.Get(ctx, key).Bytes(); err == nil {
		var vec []float32
		if json.Unmarshal(v, &vec) == nil {
			return vec, nil
		}
	}
	vec, err := c.inner.Embed(ctx, text)
	if err != nil {
		return nil, err
	}
	if data, mErr := json.Marshal(vec); mErr == nil {
		_ = c.rdb.Set(ctx, key, data, c.ttl).Err()
	}
	return vec, nil
}

// BatchEmbed caches per-text. A miss batch is forwarded to the provider.
func (c *cachedEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	var missIdx []int
	var missTexts []string
	for i, t := range texts {
		key := "embed:" + ContentMD5(t)
		if v, err := c.rdb.Get(ctx, key).Bytes(); err == nil {
			var vec []float32
			if json.Unmarshal(v, &vec) == nil {
				out[i] = vec
				continue
			}
		}
		missIdx = append(missIdx, i)
		missTexts = append(missTexts, t)
	}
	if len(missTexts) == 0 {
		return out, nil
	}
	got, err := c.inner.BatchEmbed(ctx, missTexts)
	if err != nil {
		return nil, err
	}
	for j, idx := range missIdx {
		out[idx] = got[j]
		if data, mErr := json.Marshal(out[idx]); mErr == nil {
			_ = c.rdb.Set(ctx, "embed:"+ContentMD5(missTexts[j]), data, c.ttl).Err()
		}
	}
	return out, nil
}

// Model forwards to the inner embedder (for the metric label).
func (c *cachedEmbedder) Model() string { return c.inner.Model() }
