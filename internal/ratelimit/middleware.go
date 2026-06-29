package ratelimit

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// Config tunes the QuotaMiddleware. DefaultInputTokenEstimate is the flat
// fallback pre-allocation when input is empty/unreadable; MinEstimate/MaxEstimate
// clamp the char-based estimate (design §"Token 预占算法").
type Config struct {
	DefaultInputTokenEstimate int64
	MinEstimate               int64
	MaxEstimate               int64
}

// DefaultConfig returns the design's defaults: flat 1000, clamp 500-10000.
func DefaultConfig() Config {
	return Config{
		DefaultInputTokenEstimate: 1000,
		MinEstimate:               500,
		MaxEstimate:               10000,
	}
}

// MiddlewareDeps are the collaborators the QuotaMiddleware needs. The agent_id
// comes from the URL :id param (the Authenticator already verified it matches
// the credential); the caller comes from ResolveCaller over the gin context.
type MiddlewareDeps struct {
	Store   *QuotaCache
	Counter *RedisCounter
	Config  Config
	Metrics Metrics
	NowFunc func() time.Time
}

// QuotaMiddleware enforces the 4-dimension per-Agent quota on gateway
// /api/v1/agents/:id/runs/*. Order (design §"4 维度的优先级"):
//  1. load quota config (cached 30s) — no row / disabled → c.Next()
//  2. RPM (INCR + 65s TTL) — > rpm_limit → 429 rpm_exceeded
//  3. per-user daily / hourly (INCR) — > limit → 429 user_quota_exceeded
//  4. token pre-allocation (INCRBY estimate) — > total_tokens_limit →
//     DecrTokens rollback + 429 tokens_exceeded; else c.Set token_preallocated
//
// soft_limit=true turns any breach into a metric + c.Set("quota_warn_dimensions")
// instead of a 429. Any Redis error is fail-open: metric + c.Next(), and
// token_preallocated is left unset (so the Worker does not reconcile a phantom
// allocation).
func QuotaMiddleware(deps MiddlewareDeps) gin.HandlerFunc {
	if deps.NowFunc == nil {
		deps.NowFunc = time.Now
	}
	if deps.Metrics == nil {
		deps.Metrics = noopMetrics{}
	}
	if deps.Config.DefaultInputTokenEstimate == 0 {
		deps.Config = DefaultConfig()
	}
	return func(c *gin.Context) {
		agentID := c.Param("id")
		if agentID == "" {
			c.Next()
			return
		}
		start := deps.NowFunc()

		cfg, err := deps.Store.Get(c.Request.Context(), agentID)
		if err != nil {
			deps.Metrics.RedisError("quota_load")
			c.Next()
			return
		}
		if !cfg.Enabled {
			c.Next()
			return
		}

		now := deps.NowFunc()
		ctx := c.Request.Context()
		q := quotaCheck{c: c, deps: deps, cfg: cfg, agentID: agentID, now: now, ctx: ctx}

		// RPM → per-user daily/hourly → token pre-allocation.
		if q.checkRPM() {
			return
		}
		caller, cerr := ResolveCaller(c)
		if cerr != nil {
			abortCallerUnknown(c)
			return
		}
		c.Set(CtxQuotaCaller, caller)
		q.caller = caller
		if q.checkUserDaily() || q.checkUserHourly() || q.checkTokens() {
			return
		}

		deps.Metrics.CheckDuration(deps.NowFunc().Sub(start).Seconds())
		c.Next()
	}
}

// quotaCheck carries the per-request state the dimension checks share. Each
// check returns true when it has handled the request (429/soft-warn via breach,
// or fail-open c.Next) so the caller stops the chain.
type quotaCheck struct {
	c       *gin.Context
	deps    MiddlewareDeps
	cfg     QuotaConfig
	agentID string
	caller  string
	now     time.Time
	ctx     context.Context
}

// checkRPM handles the RPM dimension. Returns true if handled (breach or
// fail-open).
func (q *quotaCheck) checkRPM() bool {
	if q.cfg.RPMLimit <= 0 {
		return false
	}
	cnt, rerr := q.deps.Counter.IncrRPM(q.ctx, q.agentID, q.now)
	if rerr != nil {
		q.deps.Metrics.RedisError("incr_rpm")
		q.c.Next()
		return true
	}
	writeLimitHeaders(q.c, "RPM", q.cfg.RPMLimit, cnt, rpmResetUnix(q.now))
	if cnt > q.cfg.RPMLimit {
		breach(q.c, q.deps, q.cfg, "rpm", cnt, q.cfg.RPMLimit, 60)
		return true
	}
	return false
}

// checkUserDaily handles the per-user daily dimension.
func (q *quotaCheck) checkUserDaily() bool {
	if q.cfg.PerUserDailyLimit <= 0 {
		return false
	}
	cnt, rerr := q.deps.Counter.IncrUserDaily(q.ctx, q.agentID, q.caller, q.now)
	if rerr != nil {
		q.deps.Metrics.RedisError("incr_user_daily")
		q.c.Next()
		return true
	}
	writeLimitHeaders(q.c, "Daily", q.cfg.PerUserDailyLimit, cnt, 0)
	if cnt > q.cfg.PerUserDailyLimit {
		breach(q.c, q.deps, q.cfg, "user_daily", cnt, q.cfg.PerUserDailyLimit, dailyRetryAfter(q.now))
		return true
	}
	return false
}

// checkUserHourly handles the per-user hourly dimension.
func (q *quotaCheck) checkUserHourly() bool {
	if q.cfg.PerUserHourlyLimit <= 0 {
		return false
	}
	cnt, rerr := q.deps.Counter.IncrUserHourly(q.ctx, q.agentID, q.caller, q.now)
	if rerr != nil {
		q.deps.Metrics.RedisError("incr_user_hourly")
		q.c.Next()
		return true
	}
	writeLimitHeaders(q.c, "Hourly", q.cfg.PerUserHourlyLimit, cnt, 0)
	if cnt > q.cfg.PerUserHourlyLimit {
		breach(q.c, q.deps, q.cfg, "user_hourly", cnt, q.cfg.PerUserHourlyLimit, hourlyRetryAfter(q.now))
		return true
	}
	return false
}

// checkTokens handles the token pre-allocation dimension (INCR + rollback on
// breach + set CtxTokenPreallocated on commit).
func (q *quotaCheck) checkTokens() bool {
	if q.cfg.TotalTokensLimit <= 0 {
		return false
	}
	estimate := estimateTokens(q.c, q.deps.Config)
	cnt, rerr := q.deps.Counter.IncrTokens(q.ctx, q.agentID, q.cfg.TotalTokensWindow, estimate, q.now)
	if rerr != nil {
		q.deps.Metrics.RedisError("incr_tokens")
		q.c.Next()
		return true
	}
	writeLimitHeaders(q.c, "Tokens", q.cfg.TotalTokensLimit, cnt, 0)
	if cnt > q.cfg.TotalTokensLimit {
		if derr := q.deps.Counter.DecrTokens(q.ctx, q.agentID, q.cfg.TotalTokensWindow, estimate); derr != nil {
			q.deps.Metrics.RedisError("decr_tokens_rollback")
		}
		breach(q.c, q.deps, q.cfg, "tokens", cnt, q.cfg.TotalTokensLimit, tokensRetryAfter(q.cfg.TotalTokensWindow, q.now))
		return true
	}
	// Pre-allocation committed. Hand it to the Gateway so the Worker can
	// reconcile (delta = real − preallocated) on run completion.
	q.c.Set(CtxTokenPreallocated, estimate)
	q.c.Set(CtxQuotaWindow, string(q.cfg.TotalTokensWindow))
	return false
}

// CtxTokenPreallocated / CtxQuotaWindow / CtxQuotaCaller are set by the
// middleware for the Gateway run-creator to copy into runs.metadata_json, and
// for the Worker reconciler to read back.
const (
	CtxTokenPreallocated = "quota_token_preallocated" //nolint:gosec // G101: ctx key name, not a credential
	CtxQuotaWindow       = "quota_window"
	CtxQuotaCaller       = "quota_caller"
)

// CtxQuotaWarnDimensions is set (non-nil) when a soft-limit breach occurred;
// the Gateway copies it into metadata so the Worker writes a quota_warn run_event.
const CtxQuotaWarnDimensions = "quota_warn_dimensions"

// breach handles a quota violation: hard limit → 429 (with Retry-After + the
// violation body); soft limit → metric + c.Set warn dimensions, then c.Next()
// (the request proceeds; per spec "软限不影响 Token 核算" the token INCR stays).
func breach(c *gin.Context, deps MiddlewareDeps, cfg QuotaConfig, dimension string, observed, limit int64, retryAfter int) {
	deps.Metrics.Breach(cfg.AgentID, dimension)
	if cfg.SoftLimit {
		c.Set(CtxQuotaWarnDimensions, []string{dimension})
		c.Next()
		return
	}
	code := breachCode(dimension)
	c.Header("Retry-After", strconv.Itoa(retryAfter))
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
		"error":               code,
		"dimension":           dimension,
		"limit":               limit,
		"observed":            observed,
		"retry_after_seconds": retryAfter,
		"message":             "quota limit exceeded for " + dimension,
		"trace_id":            c.GetString("trace_id"),
	})
}

func breachCode(dimension string) string {
	switch dimension {
	case "rpm":
		return "rpm_exceeded"
	case "user_daily", "user_hourly":
		return "user_quota_exceeded"
	case "tokens":
		return "tokens_exceeded"
	default:
		return "quota_exceeded"
	}
}

func abortCallerUnknown(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"error":    "caller_unknown",
		"message":  "no caller identity in context",
		"trace_id": c.GetString("trace_id"),
	})
}

// writeLimitHeaders writes the X-RateLimit-Limit/Remaining-{dim} headers (and
// Reset for RPM, whose minute window is the only one with a meaningful reset
// epoch). resetUnix=0 skips the Reset header.
func writeLimitHeaders(c *gin.Context, dim string, limit, count int64, resetUnix int64) {
	c.Header("X-RateLimit-Limit-"+dim, strconv.FormatInt(limit, 10))
	c.Header("X-RateLimit-Remaining-"+dim, strconv.FormatInt(remaining(limit, count), 10))
	if resetUnix > 0 {
		c.Header("X-RateLimit-Reset-"+dim, strconv.FormatInt(resetUnix, 10))
	}
}

func remaining(limit, count int64) int64 {
	if r := limit - count; r > 0 {
		return r
	}
	return 0
}

// estimateTokens returns the pre-allocation estimate: the flat default plus
// half the input body length (design §"Token 预占算法": 1 token ≈ 0.5 chars for
// Chinese-heavy input), clamped to [MinEstimate, MaxEstimate]. The body is read
// best-effort and restored; on any error the flat default is used.
func estimateTokens(c *gin.Context, cfg Config) int64 {
	est := cfg.DefaultInputTokenEstimate
	if n := bodyLenForEstimate(c); n > 0 {
		est += n / 2
	}
	if est < cfg.MinEstimate {
		est = cfg.MinEstimate
	}
	if est > cfg.MaxEstimate {
		est = cfg.MaxEstimate
	}
	return est
}

// bodyLenForEstimate reads the request body length and restores it so the
// handler can re-read. Returns 0 on any error (no body / read failure).
func bodyLenForEstimate(c *gin.Context) int64 {
	if c.Request == nil || c.Request.Body == nil {
		return 0
	}
	buf, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return 0
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(buf))
	return int64(len(buf))
}

// --- retry-after + reset helpers (all UTC, seconds) -------------------------

func dailyRetryAfter(now time.Time) int {
	return secondsUntil(nextDayBoundary(now), now)
}

func hourlyRetryAfter(now time.Time) int {
	return secondsUntil(nextHourBoundary(now), now)
}

func tokensRetryAfter(window Window, now time.Time) int {
	return secondsUntil(windowBoundary(window, now), now)
}

func rpmResetUnix(now time.Time) int64 {
	return nextMinuteBoundary(now).Unix()
}

func secondsUntil(boundary, now time.Time) int {
	d := int(boundary.Sub(now).Seconds())
	if d < 1 {
		return 1
	}
	return d
}

func nextMinuteBoundary(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), utc.Hour(), utc.Minute()+1, 0, 0, time.UTC)
}

func nextHourBoundary(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), utc.Hour()+1, 0, 0, 0, time.UTC)
}

func nextDayBoundary(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC)
}
