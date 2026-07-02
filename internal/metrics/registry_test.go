package metrics_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/PheromoneAI/pheromoneai/internal/metrics"
)

func TestDefaultRegistryIsUsable(t *testing.T) {
	// DefaultRegistry is a real registry; registering a fresh collector works.
	// Use a unique name so this does not collide with other tests that may touch
	// the package-level DefaultRegistry.
	c := metrics.NewCounter(metrics.DefaultRegistry, "test_default_counter_xyz_total", "test")
	c.Inc()
}

func TestMustRegisterStandardAddsRuntimeCollectors(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.MustRegisterStandard(reg)

	// Gathering must include the Go runtime + process collectors. We assert by
	// checking that well-known runtime metric families are present.
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	want := []string{"go_goroutines", "go_memstats_alloc_bytes", "process_resident_memory_bytes"}
	have := make(map[string]bool, len(mfs))
	for _, mf := range mfs {
		have[mf.GetName()] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("expected metric %q after MustRegisterStandard, not found in %d families", w, len(mfs))
		}
	}
}

func TestMustRegisterStandardPanicsOnDoubleRegister(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.MustRegisterStandard(reg)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic on double MustRegisterStandard, got none")
		}
	}()
	metrics.MustRegisterStandard(reg)
}

func TestNewCounterVecObserveAndGather(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := metrics.NewCounterVec(reg, "test_counter_vec_total", "test", []string{"status"})
	c.WithLabelValues("success").Inc()
	c.WithLabelValues("failed").Add(2)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	var found bool
	for _, mf := range mfs {
		if mf.GetName() == "test_counter_vec_total" {
			found = true
			var sum float64
			for _, m := range mf.GetMetric() {
				sum += m.GetCounter().GetValue()
			}
			if sum != 3 {
				t.Errorf("counter vec sum = %v, want 3", sum)
			}
		}
	}
	if !found {
		t.Error("test_counter_vec_total not gathered")
	}
}

func TestNewHistogramVecBuckets(t *testing.T) {
	reg := prometheus.NewRegistry()
	buckets := []float64{0.1, 0.5, 1}
	h := metrics.NewHistogramVec(reg, "test_hist_seconds", "test", buckets, []string{"op"})
	h.WithLabelValues("x").Observe(0.3)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "test_hist_seconds" {
			if len(mf.GetMetric()) != 1 {
				t.Errorf("expected 1 metric, got %d", len(mf.GetMetric()))
			}
			bs := mf.GetMetric()[0].GetHistogram().GetBucket()
			if len(bs) != len(buckets) {
				t.Errorf("bucket count = %d, want %d", len(bs), len(buckets))
			}
			return
		}
	}
	t.Error("test_hist_seconds not gathered")
}

func TestNewGauge(t *testing.T) {
	reg := prometheus.NewRegistry()
	g := metrics.NewGauge(reg, "test_gauge", "test")
	g.Set(42)

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "test_gauge" {
			if got := mf.GetMetric()[0].GetGauge().GetValue(); got != 42 {
				t.Errorf("gauge = %v, want 42", got)
			}
			return
		}
	}
	t.Error("test_gauge not gathered")
}

func TestNewCounterPanicsOnDuplicateName(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics.NewCounter(reg, "test_dup_counter_total", "test")
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic on duplicate counter registration")
		}
	}()
	metrics.NewCounter(reg, "test_dup_counter_total", "test")
}

// TestHelperRejectsEmptyName makes sure the helpers surface a bad name as a
// panic (prometheus rejects empty names at MustRegister).
func TestHelperRejectsEmptyName(t *testing.T) {
	reg := prometheus.NewRegistry()
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic for empty counter name")
		}
	}()
	metrics.NewCounter(reg, "", "test")
}
