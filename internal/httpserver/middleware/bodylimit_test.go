package middleware

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// readAllHandler reads the body and attaches any error via c.Error, mirroring
// the convention business handlers will use so BodyLimit can render the 413.
func readAllHandler(c *gin.Context) {
	if _, err := io.ReadAll(c.Request.Body); err != nil {
		_ = c.Error(err)
		return
	}
	c.Status(http.StatusOK)
}

// Scenario: 请求体超过上限 → 413 body_too_large。
func TestBodyLimit_Exceeds(t *testing.T) {
	r := newTestRouter(BodyLimit(16))
	r.POST("/upload", readAllHandler)

	body := strings.NewReader(strings.Repeat("x", 1024))
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/upload", body)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", w.Code)
	}
	var b struct {
		Code string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Code != "body_too_large" {
		t.Errorf("code = %q, want body_too_large", b.Code)
	}
}

// Scenario: 请求体在上限内 → 200。
func TestBodyLimit_WithinLimit(t *testing.T) {
	r := newTestRouter(BodyLimit(1024))
	r.POST("/upload", readAllHandler)

	body := strings.NewReader("small payload")
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/upload", body)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

// Scenario: maxBytes <= 0 → 不限制。
func TestBodyLimit_Disabled(t *testing.T) {
	r := newTestRouter(BodyLimit(0))
	r.POST("/upload", readAllHandler)

	body := strings.NewReader(strings.Repeat("x", 4096))
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/upload", body)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (limit disabled)", w.Code)
	}
}
