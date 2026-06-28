package httperr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// Scenario: *Error → 用其 Status/Code/Message，附 trace_id。
func TestRespond_ErrorType(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(TraceIDKey, "trace-abc")
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)

	Respond(c, New(http.StatusNotFound, "agent_not_found", "Agent 'rewriter' not found"))

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
	var b body
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Code != "agent_not_found" {
		t.Errorf("code = %q, want agent_not_found", b.Code)
	}
	if b.Message != "Agent 'rewriter' not found" {
		t.Errorf("message = %q", b.Message)
	}
	if b.TraceID != "trace-abc" {
		t.Errorf("trace_id = %q, want trace-abc", b.TraceID)
	}
}

// Scenario: 带 details 的 *Error。
func TestRespond_WithDetails(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)

	e := New(http.StatusConflict, "agent_exists", "agent already exists").
		WithDetail("agent_name", "rewriter").
		WithDetail("team_id", "team-1")
	Respond(c, e)

	var b body
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Details["agent_name"] != "rewriter" {
		t.Errorf("details.agent_name = %v", b.Details["agent_name"])
	}
	if b.Details["team_id"] != "team-1" {
		t.Errorf("details.team_id = %v", b.Details["team_id"])
	}
}

// Scenario: 非 *Error 类型 → 500 internal_error，不暴露原始 error。
func TestRespond_UnknownErrorType(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(TraceIDKey, "t-1")
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)

	Respond(c, errors.New("sql: connection refused (password=hunter2)"))

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", w.Code)
	}
	var b body
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Code != "internal_error" {
		t.Errorf("code = %q, want internal_error", b.Code)
	}
	// Original error must NOT leak into the body.
	if b.Message != "internal server error" {
		t.Errorf("message = %q, want generic internal server error", b.Message)
	}
}

// Scenario: nil error → no-op（不写响应）。
func TestRespond_NilError(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)

	Respond(c, nil)

	if w.Body.Len() != 0 {
		t.Errorf("expected no response written for nil error, got body: %s", w.Body.String())
	}
}

// Scenario: 响应已开始（SSE 中途出错）→ 不重复写 body。
func TestRespond_AlreadyWritten(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	// Simulate a flushed SSE stream: write a status + partial body through gin's
	// writer so its Written() flag flips (direct recorder writes bypass it).
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write([]byte("data: chunk\n\n"))

	Respond(c, New(http.StatusInternalServerError, "internal_error", "boom"))

	// Body must remain the SSE chunk, not a JSON error.
	if got := w.Body.String(); got != "data: chunk\n\n" {
		t.Errorf("body = %q, want untouched SSE chunk", got)
	}
}

// Scenario: 工厂变量状态码正确。
func TestFactories(t *testing.T) {
	cases := []struct {
		e      *Error
		status int
		code   string
	}{
		{ErrUnauthorized, 401, "unauthorized"},
		{ErrForbidden, 403, "forbidden"},
		{ErrNotFound, 404, "not_found"},
		{ErrConflict, 409, "conflict"},
		{ErrValidation, 422, "validation_failed"},
		{ErrInternal, 500, "internal_error"},
	}
	for _, tc := range cases {
		if tc.e.Status != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.code, tc.e.Status, tc.status)
		}
		if tc.e.Code != tc.code {
			t.Errorf("%s: code mismatch", tc.code)
		}
		if tc.e.Error() == "" {
			t.Errorf("%s: Error() empty", tc.code)
		}
	}
}
