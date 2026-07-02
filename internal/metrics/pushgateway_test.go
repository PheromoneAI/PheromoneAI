package metrics_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/PheromoneAI/pheromoneai/internal/metrics"
)

func TestPushToGatewayEmptyBaseURLNoOp(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.NewCounter(reg, "cronjob_noop_total", "test").Inc()

	// Empty baseURL: no push attempt, no error.
	if err := metrics.PushToGateway(context.Background(), "", "agent_purge", "pod-1", reg); err != nil {
		t.Errorf("empty baseURL push returned error: %v", err)
	}
}

func TestPushToGatewayEmptyJobNameSkipped(t *testing.T) {
	reg := prometheus.NewRegistry()
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer srv.Close()

	if err := metrics.PushToGateway(context.Background(), srv.URL, "", "pod-1", reg); err != nil {
		t.Errorf("empty job returned error: %v", err)
	}
	if called {
		t.Error("push endpoint should not be called for empty job name")
	}
}

func TestPushToGatewaySuccess(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.NewCounter(reg, "cronjob_success_total", "test").Inc()

	var (
		method      string
		path        string
		instanceVal string
		bodyBytes   []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		path = r.URL.Path
		// Pushgateway groups via URL path: /metrics/job/<job>/instance/<instance>
		// or query; push.Grouping("instance", v) appends /instance/<v> to the path.
		instanceVal = r.URL.Query().Get("instance")
		bodyBytes, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := metrics.PushToGateway(context.Background(), srv.URL, "agent_purge", "pod-abc", reg)
	if err != nil {
		t.Fatalf("push failed: %v", err)
	}

	if method != http.MethodPut {
		t.Errorf("method = %q, want PUT", method)
	}
	// The push library PUTs to /metrics/job/<job>{/<label>/<value>}
	if !strings.Contains(path, "/job/agent_purge") {
		t.Errorf("path %q does not contain /job/agent_purge", path)
	}
	// instance grouping may appear in path or query depending on client version;
	// accept either. Body must carry the metric.
	if !strings.Contains(string(bodyBytes), "cronjob_success_total") {
		t.Errorf("push body does not contain metric: %s", bodyBytes)
	}
	// instance label should reach the gateway somehow.
	if instanceVal != "pod-abc" && !strings.Contains(path, "pod-abc") {
		t.Errorf("instance pod-abc not found in path %q or query (instance=%q)", path, instanceVal)
	}
}

func TestPushToGatewayFailureReturnsErrorButNoPanic(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.NewCounter(reg, "cronjob_fail_total", "test").Inc()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	err := metrics.PushToGateway(context.Background(), srv.URL, "agent_purge", "pod-1", reg)
	if err == nil {
		t.Error("expected error when pushgateway returns 500, got nil")
	}
	// No panic is the main contract; the cronjob must continue to exit normally.
}
