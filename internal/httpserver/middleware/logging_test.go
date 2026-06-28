package middleware

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// captureLogger swaps slog's default for one writing to a buffer, runs fn, and
// returns the captured text. middleware.Logging uses logging.L(), which falls
// back to slog.Default() when logging.Init has not run — so this is effective in
// tests.
func captureLogger(fn func()) string {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(prev)
	fn()
	return buf.String()
}

// Scenario: 正常请求 → 两条日志（started/completed），带相同 request_id。
func TestLogging_TwoLinesSameRequestID(t *testing.T) {
	r := newTestRouter(RequestID(), Logging("admin"))
	r.GET("/x", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	out := captureLogger(func() {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
		req.Header.Set("X-Request-Id", "rid-sync")
		r.ServeHTTP(w, req)
	})

	if !strings.Contains(out, "http_request_started") {
		t.Errorf("missing started line:\n%s", out)
	}
	if !strings.Contains(out, "http_request_completed") {
		t.Errorf("missing completed line:\n%s", out)
	}
	// Both lines must carry the same request_id.
	if cnt := strings.Count(out, `"request_id":"rid-sync"`); cnt != 2 {
		t.Errorf("request_id rid-sync appears %d times, want 2:\n%s", cnt, out)
	}
	// instance label present.
	if !strings.Contains(out, `"instance":"admin"`) {
		t.Errorf("missing instance label:\n%s", out)
	}
}

// Scenario: 日志不含请求体内容（仅 content_length/content_type）。
func TestLogging_NoBodyContent(t *testing.T) {
	r := newTestRouter(RequestID(), Logging("gateway"))
	r.POST("/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	out := captureLogger(func() {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/login", strings.NewReader(`{"password":"hunter2"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
	})

	if strings.Contains(out, "hunter2") {
		t.Errorf("body content leaked into logs:\n%s", out)
	}
	// content_length should be recorded instead.
	if !strings.Contains(out, "content_length") {
		t.Errorf("missing content_length field:\n%s", out)
	}
}

// Scenario: trace_id 在两条日志中都出现（traceparent 注入）。
func TestLogging_TraceIDPropagated(t *testing.T) {
	r := newTestRouter(RequestID(), Logging("admin"))
	r.GET("/x", func(c *gin.Context) {
		// touch the context so the request-scoped logger path is exercised.
		_ = c.Request.Context()
		c.Status(http.StatusOK)
	})

	out := captureLogger(func() {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
		req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
		r.ServeHTTP(w, req)
	})

	if cnt := strings.Count(out, `"trace_id":"0af7651916cd43dd8448eb211c80319c"`); cnt != 2 {
		t.Errorf("trace_id appears %d times, want 2:\n%s", cnt, out)
	}
}
