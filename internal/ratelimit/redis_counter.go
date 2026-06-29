package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Window is the total-tokens quota window (mirrors agent_quotas.total_tokens_window
// CHECK: day/week/month). It bounds the Redis token-counter key naming + the
// EXPIREAT natural boundary.
type Window string

const (
	WindowDay   Window = "day"
	WindowWeek  Window = "week"
	WindowMonth Window = "month"
)

// CounterResult is what an INCR-style check returns: the count after the
// increment and (for tokens) the limit the caller is comparing against. The
// middleware uses Count to decide breach and Remaining for response headers.
type CounterResult struct {
	Count     int64
	Limit     int64
	Remaining int64
}

// RedisCmds is the subset of redis.Client commands the counter uses. Declared
// here so unit tests can fake the Redis layer (key construction + TTL/EXPIREAT
// boundary math is the real logic under test); testcontainers covers the real
// client in integration tests.
type RedisCmds interface {
	Incr(ctx context.Context, key string) *redis.IntCmd
	Expire(ctx context.Context, key string, expiration time.Duration) *redis.BoolCmd
	IncrBy(ctx context.Context, key string, value int64) *redis.IntCmd
	DecrBy(ctx context.Context, key string, decrement int64) *redis.IntCmd
	ExpireAt(ctx context.Context, key string, tm time.Time) *redis.BoolCmd
	Get(ctx context.Context, key string) *redis.StringCmd
	Scan(ctx context.Context, cursor uint64, match string, count int64) *redis.ScanCmd
}

// RedisCounter wraps the 4-dimension quota counters. All keys are scoped by
// agent_id; the per-user dimensions also carry the caller string from
// ResolveCaller. Key templates (spec "Redis 计数器 TTL"):
//
//	quota:{agent_id}:rpm:{yyyymmddhhmm}             — RPM, 65s TTL
//	quota:{agent_id}:user:{caller}:d:{yyyymmdd}     — per-user daily, 25h TTL
//	quota:{agent_id}:user:{caller}:h:{yyyymmddhh}   — per-user hourly, 65min TTL
//	quota:{agent_id}:tokens:{window}                — total tokens, EXPIREAT window boundary
type RedisCounter struct {
	rdb RedisCmds
}

// NewRedisCounter wraps a redis client (or any RedisCmds fake).
func NewRedisCounter(rdb RedisCmds) *RedisCounter {
	return &RedisCounter{rdb: rdb}
}

// IncrRPM increments the per-minute RPM counter and sets a 65s TTL (covers the
// 1-minute natural window + buffer). Returns the count after increment.
func (c *RedisCounter) IncrRPM(ctx context.Context, agentID string, now time.Time) (int64, error) {
	key := rpmKey(agentID, now)
	cnt, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if err := c.rdb.Expire(ctx, key, 65*time.Second).Err(); err != nil {
		return 0, err
	}
	return cnt, nil
}

// IncrUserDaily increments the per-user daily counter (25h TTL, cross-night
// compatible) and returns the count.
func (c *RedisCounter) IncrUserDaily(ctx context.Context, agentID, caller string, now time.Time) (int64, error) {
	key := userDailyKey(agentID, caller, now)
	cnt, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if err := c.rdb.Expire(ctx, key, 25*time.Hour).Err(); err != nil {
		return 0, err
	}
	return cnt, nil
}

// IncrUserHourly increments the per-user hourly counter (65min TTL) and returns
// the count.
func (c *RedisCounter) IncrUserHourly(ctx context.Context, agentID, caller string, now time.Time) (int64, error) {
	key := userHourlyKey(agentID, caller, now)
	cnt, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if err := c.rdb.Expire(ctx, key, 65*time.Minute).Err(); err != nil {
		return 0, err
	}
	return cnt, nil
}

// IncrTokens adds delta (may be negative — used by the reconciler to correct the
// pre-allocation) to the token counter and refreshes the EXPIREAT to the window's
// natural boundary (UTC). Returns the count after the increment.
func (c *RedisCounter) IncrTokens(ctx context.Context, agentID string, window Window, delta int64, now time.Time) (int64, error) {
	key := tokensKey(agentID, window)
	cnt, err := c.rdb.IncrBy(ctx, key, delta).Result()
	if err != nil {
		return 0, err
	}
	if err := c.rdb.ExpireAt(ctx, key, windowBoundary(window, now)).Err(); err != nil {
		return 0, err
	}
	return cnt, nil
}

// DecrTokens subtracts delta (roll back / reconcile-failure full refund). It
// does NOT refresh the TTL — the key already exists from the pre-allocation.
func (c *RedisCounter) DecrTokens(ctx context.Context, agentID string, window Window, delta int64) error {
	return c.rdb.DecrBy(ctx, tokensKey(agentID, window), delta).Err()
}

// TokensCurrent reads the current token counter for usage reporting. Returns 0
// for a missing key (redis.Nil).
func (c *RedisCounter) TokensCurrent(ctx context.Context, agentID string, window Window) (int64, error) {
	v, err := c.rdb.Get(ctx, tokensKey(agentID, window)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return v, err
}

// RPMCurrent reads the current-minute RPM counter for usage reporting.
func (c *RedisCounter) RPMCurrent(ctx context.Context, agentID string, now time.Time) (int64, error) {
	v, err := c.rdb.Get(ctx, rpmKey(agentID, now)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return v, err
}

// TopCallers scans today's per-user daily counters and returns up to limit
// caller keys (the caller strings, e.g. "token:abc" / "user:u1") with their
// counts, highest first. Used by GET /quota/usage.
func (c *RedisCounter) TopCallers(ctx context.Context, agentID string, now time.Time, limit int) ([]CallerUsage, error) {
	pattern := fmt.Sprintf("quota:%s:user:*:d:%s", agentID, now.UTC().Format("20060102"))
	var keys []string
	var cursor uint64
	for {
		ks, next, err := c.rdb.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, err
		}
		keys = append(keys, ks...)
		cursor = next
		if cursor == 0 {
			break
		}
	}
	// Extract caller from key "quota:{agent}:user:{caller}:d:{date}" and read count.
	out := make([]CallerUsage, 0, len(keys))
	for _, k := range keys {
		caller := callerFromDailyKey(k, agentID)
		if caller == "" {
			continue
		}
		cnt, err := c.rdb.Get(ctx, k).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		if errors.Is(err, redis.Nil) {
			cnt = 0
		}
		out = append(out, CallerUsage{Caller: caller, Count: cnt})
	}
	sortCallersDesc(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CallerUsage is one row of the top-callers usage report.
type CallerUsage struct {
	Caller string
	Count  int64
}

// --- key construction --------------------------------------------------------

func rpmKey(agentID string, now time.Time) string {
	return fmt.Sprintf("quota:%s:rpm:%s", agentID, now.UTC().Format("200601021504"))
}

func userDailyKey(agentID, caller string, now time.Time) string {
	return fmt.Sprintf("quota:%s:user:%s:d:%s", agentID, caller, now.UTC().Format("20060102"))
}

func userHourlyKey(agentID, caller string, now time.Time) string {
	return fmt.Sprintf("quota:%s:user:%s:h:%s", agentID, caller, now.UTC().Format("2006010215"))
}

func tokensKey(agentID string, window Window) string {
	return fmt.Sprintf("quota:%s:tokens:%s", agentID, window)
}

// callerFromDailyKey extracts the {caller} segment from
// "quota:{agent}:user:{caller}:d:{date}". Returns "" on a mismatch.
func callerFromDailyKey(key, agentID string) string {
	prefix := fmt.Sprintf("quota:%s:user:", agentID)
	if len(key) <= len(prefix) || key[:len(prefix)] != prefix {
		return ""
	}
	rest := key[len(prefix):] // "{caller}:d:{date}"
	idx := strings.LastIndex(rest, ":d:")
	if idx < 0 {
		return ""
	}
	return rest[:idx]
}

// windowBoundary returns the UTC natural boundary for the window containing now:
// day → next 00:00:00, week → next Monday 00:00:00, month → first of next month
// 00:00:00. (spec "Token 窗口 EXPIREAT 自然边界".)
func windowBoundary(window Window, now time.Time) time.Time {
	utc := now.UTC()
	switch window {
	case WindowDay:
		return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC)
	case WindowWeek:
		// ISO weekday: Sunday=7 → next Monday.
		daysUntilMonday := (8 - int(utc.Weekday())) % 7
		if daysUntilMonday == 0 {
			daysUntilMonday = 7
		}
		return time.Date(utc.Year(), utc.Month(), utc.Day()+daysUntilMonday, 0, 0, 0, 0, time.UTC)
	case WindowMonth:
		return time.Date(utc.Year(), utc.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	default:
		// Unknown window: fall back to day boundary (never happens — CHECK constraint).
		return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC)
	}
}

// sortCallersDesc sorts by Count descending (simple insertion sort; N is small,
// capped at the SCAN match which is bounded by active callers < 1000).
func sortCallersDesc(s []CallerUsage) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1].Count < s[j].Count; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}
