//go:build integration

package redisstore_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func redisCfg(url string) config.RedisConfig {
	return config.RedisConfig{
		URL:          url,
		PoolSize:     5,
		MinIdleConns: 1,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	}
}

// Scenario: Open 连接可达的 Redis → 返回 Client，Ping 通过。
func TestOpen_Ping(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewRedis(ctx, t)

	c, err := redisstore.Open(ctx, redisCfg(h.URL))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if err := c.Ping(ctx); err != nil {
		t.Errorf("Ping after Open: %v", err)
	}
}

// Scenario: Open 后能执行 SET/GET，证明连接池可用。
func TestOpen_SetGet(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewRedis(ctx, t)

	c, err := redisstore.Open(ctx, redisCfg(h.URL))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if err := c.Set(ctx, "k", "v", 0).Err(); err != nil {
		t.Fatalf("SET: %v", err)
	}
	got, err := c.Get(ctx, "k").Result()
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if got != "v" {
		t.Errorf("GET = %q, want v", got)
	}
}

// Scenario: 不可达的 Redis → Open 返回 error。
func TestOpen_Unreachable(t *testing.T) {
	ctx := context.Background()
	cfg := redisCfg("redis://127.0.0.1:1/0")

	_, err := redisstore.Open(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for unreachable Redis, got nil")
	}
	// Ping failure surfaces a dial error; just assert non-nil and contextual.
	if !strings.Contains(err.Error(), "redis") && !strings.Contains(err.Error(), "ping") {
		t.Errorf("error %q should mention redis/ping", err.Error())
	}
}

// Scenario: 不合法 URL → Open 返回 parse error。
func TestOpen_InvalidURL(t *testing.T) {
	ctx := context.Background()
	_, err := redisstore.Open(ctx, redisCfg("not-a-url"))
	if err == nil {
		t.Fatal("expected error for invalid URL, got nil")
	}
	if !strings.Contains(err.Error(), "parse") && !strings.Contains(err.Error(), "redis url") {
		t.Errorf("error %q should mention parse/redis url", err.Error())
	}
}
