package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/health"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakePinger struct{ err error }

func (f *fakePinger) Ping(context.Context) error { return f.err }

// Scenario: GET /health → 始终 200 {"status":"ok"}。
func TestLiveness_AlwaysOK(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health", nil)

	Liveness(c)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	var b map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b["status"] != "ok" {
		t.Errorf("status = %q, want ok", b["status"])
	}
}

// Scenario: /ready，PG+Redis ok → 200。
func TestReadiness_Healthy(t *testing.T) {
	r := gin.New()
	r.GET("/ready", Readiness(health.Deps{PG: &fakePinger{}, Redis: &fakePinger{}}))

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ready", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	var b health.Result
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Status != "ready" {
		t.Errorf("status = %q, want ready", b.Status)
	}
}

// Scenario: /ready，PG 失败 → 503，body 含 postgres error。
func TestReadiness_PGDown(t *testing.T) {
	r := gin.New()
	r.GET("/ready", Readiness(health.Deps{
		PG:    &fakePinger{err: errors.New("no connection")},
		Redis: &fakePinger{},
	}))

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ready", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", w.Code)
	}
	var b health.Result
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Status != "not_ready" {
		t.Errorf("status = %q, want not_ready", b.Status)
	}
	if b.Postgres != "error: no connection" {
		t.Errorf("postgres = %q", b.Postgres)
	}
	if b.Redis != "ok" {
		t.Errorf("redis = %q, want ok", b.Redis)
	}
}
