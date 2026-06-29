package ratelimit

import (
	"context"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
)

// QuotaConfig is the per-Agent quota configuration (one row in agent_quotas).
// Limits ≤ 0 mean "no limit on that dimension" (the middleware skips it).
// SoftLimit=true makes a breach a warn (metric + run_events) instead of a 429.
type QuotaConfig struct {
	AgentID            string
	TotalTokensLimit   int64 // 0 = unlimited
	TotalTokensWindow  Window
	PerUserDailyLimit  int64
	PerUserHourlyLimit int64
	RPMLimit           int64
	SoftLimit          bool
	Enabled            bool
	UpdatedBy          string
}

// DefaultQuotaConfig is the "no row / disabled" config returned when an Agent
// has no agent_quotas row: every dimension unlimited, soft_limit off, disabled.
func DefaultQuotaConfig(agentID string) QuotaConfig {
	return QuotaConfig{
		AgentID:           agentID,
		TotalTokensWindow: WindowMonth,
		Enabled:           false,
	}
}

// QuotaStore is the agent_quotas CRUD + read interface (consumed by the
// middleware, the admin quota handler, and the LRU cache loader). The pg
// implementation lives in internal/store/pg; declaring it here keeps ratelimit
// free of a pg import (no worker↔ratelimit cycle).
type QuotaStore interface {
	// Get returns the quota config for an agent, or (DefaultQuotaConfig, nil)
	// when no row exists (NOT an error).
	Get(ctx context.Context, agentID string) (QuotaConfig, error)
	// Upsert creates or updates the quota config (UPSERT on agent_id PK).
	Upsert(ctx context.Context, q QuotaConfig) error
	// Delete removes the quota row (Agent returns to unlimited).
	Delete(ctx context.Context, agentID string) error
}

// QuotaCache is a 30s TTL LRU over QuotaStore.Get, so the middleware does not
// hit PG on every request (design §"跨 Gateway 实例的缓存失效"). Update/Delete on
// the same instance call Invalidate; cross-instance staleness is bounded by the
// 30s TTL (Pub/Sub broadcast is a v0.2 non-goal).
type QuotaCache struct {
	store   QuotaStore
	cache   *lru.Cache[string, quotaCacheEntry]
	ttl     time.Duration
	nowFunc func() time.Time
}

type quotaCacheEntry struct {
	cfg    QuotaConfig
	bornAt time.Time
}

// NewQuotaCache wraps store with a 30s TTL LRU (capacity 1024).
func NewQuotaCache(store QuotaStore) *QuotaCache {
	return newQuotaCache(store, 1024, 30*time.Second, time.Now)
}

func newQuotaCache(store QuotaStore, size int, ttl time.Duration, now func() time.Time) *QuotaCache {
	c, _ := lru.New[string, quotaCacheEntry](size)
	return &QuotaCache{store: store, cache: c, ttl: ttl, nowFunc: now}
}

// Get returns the cached config or loads it from the store. A stale entry
// (age > ttl) is evicted and reloaded. Store errors propagate (the middleware
// treats them as fail-open).
func (c *QuotaCache) Get(ctx context.Context, agentID string) (QuotaConfig, error) {
	if e, ok := c.cache.Get(agentID); ok && c.nowFunc().Sub(e.bornAt) <= c.ttl {
		return e.cfg, nil
	}
	cfg, err := c.store.Get(ctx, agentID)
	if err != nil {
		return cfg, err
	}
	c.cache.Add(agentID, quotaCacheEntry{cfg: cfg, bornAt: c.nowFunc()})
	return cfg, nil
}

// Invalidate drops the cached config for an agent (called after Upsert/Delete
// on the same instance).
func (c *QuotaCache) Invalidate(agentID string) {
	c.cache.Remove(agentID)
}

// HistoryPoint is one day of the usage history curve (GET /quota/history).
type HistoryPoint struct {
	Day      time.Time
	Requests int64
	Tokens   int64
}

// HistoryStore reads the per-day usage aggregation from the runs table,
// excluding sandbox/eval runs. Implemented by pg.RunStore (or a dedicated read
// store) — the SQL is the design's "历史曲线 SQL".
type HistoryStore interface {
	QuotaHistory(ctx context.Context, agentID string, days int) ([]HistoryPoint, error)
}

// Metrics is the optional observability sink the middleware + reconciler report
// to. Nil-safe via NewMetrics; production wires a Prometheus implementation,
// tests use a noop.
type Metrics interface {
	Breach(agentID, dimension string)
	RedisError(operation string)
	CheckDuration(seconds float64)
}

// noopMetrics is the default when none is wired.
type noopMetrics struct{}

func (noopMetrics) Breach(_, _ string)      {}
func (noopMetrics) RedisError(_ string)     {}
func (noopMetrics) CheckDuration(_ float64) {}

var _ Metrics = noopMetrics{}
