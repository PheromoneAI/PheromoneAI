package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

func newTestRouter(mw ...gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(mw...)
	return r
}

// Scenario: 入站含 X-Request-Id → 复用并回显。
func TestRequestID_ReusesInbound(t *testing.T) {
	r := newTestRouter(RequestID())
	r.GET("/", func(c *gin.Context) {
		if got := c.GetString(httperr.RequestIDKey); got != "abc-123" {
			t.Errorf("request_id = %q, want abc-123", got)
		}
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "abc-123")
	r.ServeHTTP(w, req)

	if got := w.Header().Get("X-Request-Id"); got != "abc-123" {
		t.Errorf("response X-Request-Id = %q, want abc-123", got)
	}
}

// Scenario: 入站不含 X-Request-Id → 生成 UUID v4 并回显。
func TestRequestID_GeneratesWhenAbsent(t *testing.T) {
	r := newTestRouter(RequestID())
	r.GET("/", func(c *gin.Context) {
		rid := c.GetString(httperr.RequestIDKey)
		if rid == "" {
			t.Error("request_id empty, want generated UUID")
		}
		if len(rid) != 36 { // UUID v4 string length
			t.Errorf("request_id = %q, want 36-char UUID", rid)
		}
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	r.ServeHTTP(w, req)

	if got := w.Header().Get("X-Request-Id"); got == "" {
		t.Error("response X-Request-Id empty, want generated UUID")
	}
}

// Scenario: 解析 traceparent → trace_id/span_id 写入 context。
func TestRequestID_ParsesTraceparent(t *testing.T) {
	r := newTestRouter(RequestID())
	r.GET("/", func(c *gin.Context) {
		if got := c.GetString(httperr.TraceIDKey); got != "0af7651916cd43dd8448eb211c80319c" {
			t.Errorf("trace_id = %q", got)
		}
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	r.ServeHTTP(w, req)
}

// Scenario: 畸形 traceparent → 不注入 trace_id（不报错）。
func TestRequestID_MalformedTraceparent(t *testing.T) {
	cases := []string{
		"",
		"garbage",
		"00-short-b7ad6b7169203331-01", // trace_id too short
		"00-0af7651916cd43dd8448eb211c80319c-short-01",            // span_id too short
		"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331",    // only 3 parts
		"00-0af7651916cd43dd8448eb211c80319g-b7ad6b7169203331-01", // non-hex
	}
	for _, tp := range cases {
		t.Run(tp, func(t *testing.T) {
			r := newTestRouter(RequestID())
			r.GET("/", func(c *gin.Context) {
				if got := c.GetString(httperr.TraceIDKey); got != "" {
					t.Errorf("trace_id = %q, want empty for malformed traceparent", got)
				}
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			if tp != "" {
				req.Header.Set("traceparent", tp)
			}
			r.ServeHTTP(w, req)
		})
	}
}
