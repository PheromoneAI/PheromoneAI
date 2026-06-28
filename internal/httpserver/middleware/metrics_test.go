package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// collectCounter fetches the sum of a CounterVec matching the given labels.
func collectCounter(t *testing.T, reg *prometheus.Registry, name string, labels map[string]string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			if matchLabels(m, labels) {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func matchLabels(m *dto.Metric, want map[string]string) bool {
	got := map[string]string{}
	for _, l := range m.GetLabel() {
		got[l.GetName()] = l.GetValue()
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// Scenario: 一次请求 → http_requests_total 自增，path 用 route template。
func TestMetrics_RequestCounted(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg, "admin")
	r := newTestRouter(m.Handler())
	r.GET("/api/agents/:name", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/agents/rewriter", nil)
	r.ServeHTTP(w, req)

	got := collectCounter(t, reg, "http_requests_total", map[string]string{
		"instance": "admin", "method": "GET", "path": "/api/agents/:name", "status": "200",
	})
	if got != 1 {
		t.Errorf("http_requests_total = %v, want 1", got)
	}
}

// Scenario: 不存在的路由 → path label 标记为 not_found。
func TestMetrics_NotFoundPath(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg, "gateway")
	r := newTestRouter(m.Handler())
	// No routes registered; everything 404s.

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/nope", nil)
	r.ServeHTTP(w, req)

	got := collectCounter(t, reg, "http_requests_total", map[string]string{
		"instance": "gateway", "method": "GET", "path": "not_found",
	})
	if got != 1 {
		t.Errorf("not_found counter = %v, want 1", got)
	}
}

// Scenario: 两个 server 各自 registry → 不冲突（同进程多实例隔离）。
func TestMetrics_PerRegistryIsolation(t *testing.T) {
	regA := prometheus.NewRegistry()
	regB := prometheus.NewRegistry()
	NewMetrics(regA, "admin")
	NewMetrics(regB, "gateway") // must not panic on duplicate registration

	// Both registries expose their own series.
	if _, err := regA.Gather(); err != nil {
		t.Fatalf("regA gather: %v", err)
	}
	if _, err := regB.Gather(); err != nil {
		t.Fatalf("regB gather: %v", err)
	}
}
