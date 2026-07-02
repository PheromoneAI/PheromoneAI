//go:build integration

package memory_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/PheromoneAI/pheromoneai/internal/memory"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// newRedisClient opens a redisstore.Client against a fresh testcontainers
// Redis, closed via t.Cleanup.
func newRedisClient(t *testing.T) *redisstore.Client {
	t.Helper()
	ctx := context.Background()
	rh := dbtest.NewRedis(ctx, t)
	rdb, err := redisstore.Open(ctx, redisstore.Config{URL: rh.URL})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// Scenario: Embedding 缓存命中跳过 provider 调用，未命中写缓存。
func TestCachedEmbedder_HitSkipsProvider(t *testing.T) {
	ctx := context.Background()
	rdb := newRedisClient(t)

	fake := &countingEmbedder{}
	cached := memory.WithCache(fake, rdb.Client)

	// First call: miss → provider called, result cached.
	v1, err := cached.Embed(ctx, "hello")
	require.NoError(t, err)
	require.Equal(t, 1, fake.calls)
	require.NotEmpty(t, v1)

	// Second call same text: cache hit → provider NOT called again.
	v2, err := cached.Embed(ctx, "hello")
	require.NoError(t, err)
	require.Equal(t, 1, fake.calls, "cache hit should skip provider")
	require.Equal(t, v1, v2)

	// Different text: miss → provider called.
	_, err = cached.Embed(ctx, "world")
	require.NoError(t, err)
	require.Equal(t, 2, fake.calls)
}

// Scenario: WithCache(nil) 禁用缓存 → 每次调 provider。
func TestCachedEmbedder_NilRedisNoCache(t *testing.T) {
	ctx := context.Background()
	fake := &countingEmbedder{}
	uncached := memory.WithCache(fake, nil)

	for i := 0; i < 3; i++ {
		_, err := uncached.Embed(ctx, "same")
		require.NoError(t, err)
	}
	require.Equal(t, 3, fake.calls, "nil redis must not cache")
}

// countingEmbedder is the test fake for the Embedder interface (external test
// package, so it cannot reuse memory.fakeEmbedder).
type countingEmbedder struct {
	calls int
}

func (c *countingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	c.calls++
	return []float32{0.1, 0.2, 0.3}, nil
}

func (c *countingEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	c.calls++
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(i)}
	}
	return out, nil
}

func (c *countingEmbedder) Model() string { return "fake" }
