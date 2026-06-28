package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// Scenario: handler panic → 500 internal_error，不暴露 panic 详情，附 X-Request-Id。
func TestRecover_PanicReturns500(t *testing.T) {
	r := newTestRouter(RequestID(), Recover("admin"))
	r.GET("/boom", func(c *gin.Context) { panic("db connection lost: password=hunter2") })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/boom", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", w.Code)
	}
	var b struct {
		Code    string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Code != "internal_error" {
		t.Errorf("code = %q, want internal_error", b.Code)
	}
	// Panic detail must NOT leak.
	if b.Message != "internal server error" {
		t.Errorf("message = %q, want generic", b.Message)
	}
	if got := w.Header().Get("X-Request-Id"); got == "" {
		t.Error("X-Request-Id header missing on panic response")
	}
}

// Scenario: 正常请求 → 不触发 recover，handler 正常响应。
func TestRecover_NoPanic(t *testing.T) {
	r := newTestRouter(RequestID(), Recover("admin"))
	r.GET("/ok", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ok", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

// Scenario: panic 后 request_id 仍可从 context 取到（recover 用 c.GetString）。
func TestRecover_PreservesRequestID(t *testing.T) {
	r := newTestRouter(RequestID(), Recover("admin"))
	r.GET("/boom", func(c *gin.Context) { panic("x") })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/boom", nil)
	req.Header.Set("X-Request-Id", "rid-777")
	r.ServeHTTP(w, req)

	if got := w.Header().Get("X-Request-Id"); got != "rid-777" {
		t.Errorf("X-Request-Id = %q, want rid-777", got)
	}
}
