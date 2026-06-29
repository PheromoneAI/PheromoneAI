package ratelimit

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// CallbackIPMiddleware applies a fixed per-IP RPM limit to the async-MCP
// callback route (/api/v1/callbacks/mcp/*), independent of agent_quotas (spec
// §"callback 端点 IP 限流"). External MCP servers hold no AK/SK, so the only
// signal is the client IP; the limit is a coarse abuse guard (default 60/min/IP).
//
// key = "callback:rpm:{client_ip}:{yyyymmddhhmm}", INCR + EXPIRE 65s.
// count > limit → 429 + Retry-After 60. Redis errors are fail-open (the callback
// path is critical for tool completion; a Redis blip must not drop it).
func CallbackIPMiddleware(counter *RedisCounter, limit int64, nowFunc func() time.Time, metrics Metrics) gin.HandlerFunc {
	if limit <= 0 {
		limit = 60
	}
	if nowFunc == nil {
		nowFunc = time.Now
	}
	if metrics == nil {
		metrics = noopMetrics{}
	}
	return func(c *gin.Context) {
		ip := c.ClientIP()
		now := nowFunc()
		cnt, err := counter.IncrCallbackIP(c.Request.Context(), ip, now)
		if err != nil {
			metrics.RedisError("incr_callback_ip")
			c.Next()
			return
		}
		c.Header("X-RateLimit-Limit-Callback", strconv.FormatInt(limit, 10))
		c.Header("X-RateLimit-Remaining-Callback", strconv.FormatInt(remaining(limit, cnt), 10))
		if cnt > limit {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error":               "rpm_exceeded",
				"dimension":           "callback_ip",
				"limit":               limit,
				"observed":            cnt,
				"retry_after_seconds": 60,
				"message":             "callback IP rate limit exceeded",
				"trace_id":            c.GetString("trace_id"),
			})
			return
		}
		c.Next()
	}
}

// IncrCallbackIP increments the per-IP callback RPM counter (65s TTL) and
// returns the count. Key: "callback:rpm:{ip}:{yyyymmddhhmm}".
func (c *RedisCounter) IncrCallbackIP(ctx context.Context, ip string, now time.Time) (int64, error) {
	key := callbackKey(ip, now)
	cnt, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if err := c.rdb.Expire(ctx, key, 65*time.Second).Err(); err != nil {
		return 0, err
	}
	return cnt, nil
}

// callbackKey builds the per-IP callback RPM key.
func callbackKey(ip string, now time.Time) string {
	return fmt.Sprintf("callback:rpm:%s:%s", ip, now.UTC().Format("200601021504"))
}
