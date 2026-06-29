package ratelimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestCallbackIPMiddleware_Pass(t *testing.T) {
	f := newFakeRedis()
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.POST("/cb", CallbackIPMiddleware(NewRedisCounter(f), 60, func() time.Time { return fixedNow }, nil), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/cb", strings.NewReader("{}"))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-RateLimit-Limit-Callback") != "60" {
		t.Errorf("Limit-Callback = %q, want 60", w.Header().Get("X-RateLimit-Limit-Callback"))
	}
}

func TestCallbackIPMiddleware_Breach429(t *testing.T) {
	f := newFakeRedis()
	// Pre-seed at the limit; next incr breaches.
	f.values["callback:rpm:1.2.3.4:202606301234"] = 60
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.POST("/cb", CallbackIPMiddleware(NewRedisCounter(f), 60, func() time.Time { return fixedNow }, nil), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/cb", strings.NewReader("{}"))
	req.RemoteAddr = "1.2.3.4:1234"
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", w.Code)
	}
	if !strings.Contains(w.Body.String(), "rpm_exceeded") {
		t.Errorf("body = %s, want rpm_exceeded", w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}
}

func TestCallbackIPMiddleware_RedisErrorFailOpen(t *testing.T) {
	f := newFakeRedis()
	f.incrErr = errFakeRedisDown
	m := &recordingMetrics{}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.POST("/cb", CallbackIPMiddleware(NewRedisCounter(f), 60, func() time.Time { return fixedNow }, m), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/cb", strings.NewReader("{}"))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (fail-open)", w.Code)
	}
	if len(m.redisErrors) == 0 || m.redisErrors[0] != "incr_callback_ip" {
		t.Errorf("redisErrors = %v, want [incr_callback_ip]", m.redisErrors)
	}
}

func TestCallbackIPMiddleware_DefaultLimit60(t *testing.T) {
	// limit <= 0 → defaults to 60.
	f := newFakeRedis()
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.POST("/cb", CallbackIPMiddleware(NewRedisCounter(f), 0, func() time.Time { return fixedNow }, nil), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/cb", strings.NewReader("{}"))
	r.ServeHTTP(w, req)
	if w.Header().Get("X-RateLimit-Limit-Callback") != "60" {
		t.Errorf("Limit-Callback = %q, want 60 (default)", w.Header().Get("X-RateLimit-Limit-Callback"))
	}
}
