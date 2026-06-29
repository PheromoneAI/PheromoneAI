package streambridge

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func newTestMetrics(t *testing.T) *Metrics {
	t.Helper()
	reg := prometheus.NewRegistry()
	m, err := NewMetrics(reg)
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	return m
}

func collectCounter(t *testing.T, reg *prometheus.Registry, name string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == name {
			return mf.GetMetric()[0].GetCounter().GetValue()
		}
	}
	return 0
}

func collectGauge(t *testing.T, reg *prometheus.Registry, name string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == name {
			return mf.GetMetric()[0].GetGauge().GetValue()
		}
	}
	return 0
}

func collectCounterLabel(t *testing.T, reg *prometheus.Registry, name, label, val string) float64 {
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
			match := false
			for _, lp := range m.GetLabel() {
				if lp.GetName() == label && lp.GetValue() == val {
					match = true
				}
			}
			if match {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestMetrics_PublishTotalByEventType(t *testing.T) {
	m := newTestMetrics(t)
	m.IncPublish("token")
	m.IncPublish("token")
	m.IncPublish("thinking")

	if got := collectCounterLabel(t, m.registry, "streambridge_publish_total", "event_type", "token"); got != 2 {
		t.Fatalf("publish_total token = %v, want 2", got)
	}
	if got := collectCounterLabel(t, m.registry, "streambridge_publish_total", "event_type", "thinking"); got != 1 {
		t.Fatalf("publish_total thinking = %v, want 1", got)
	}
}

func TestMetrics_SubscribeActiveGauge(t *testing.T) {
	m := newTestMetrics(t)
	m.IncSubscribeActive()
	m.IncSubscribeActive()
	m.DecSubscribeActive()

	if got := collectGauge(t, m.registry, "streambridge_subscribe_active"); got != 1 {
		t.Fatalf("subscribe_active = %v, want 1", got)
	}
}

func TestMetrics_BufferSizeGauge(t *testing.T) {
	m := newTestMetrics(t)
	m.SetBufferSize(42)
	if got := collectGauge(t, m.registry, "streambridge_buffer_size"); got != 42 {
		t.Fatalf("buffer_size = %v, want 42", got)
	}
	m.SetBufferSize(0)
	if got := collectGauge(t, m.registry, "streambridge_buffer_size"); got != 0 {
		t.Fatalf("buffer_size = %v, want 0", got)
	}
}

func TestMetrics_RedisDisconnectedCounter(t *testing.T) {
	m := newTestMetrics(t)
	m.IncRedisDisconnected()
	m.IncRedisDisconnected()
	if got := collectCounter(t, m.registry, "streambridge_redis_disconnected_seconds_total"); got != 2 {
		t.Fatalf("redis_disconnected = %v, want 2", got)
	}
}

func TestMetrics_ObserveLatency(t *testing.T) {
	m := newTestMetrics(t)
	m.ObservePublishLatency(0.012)
	// No assertion on bucket counts (brittle); just ensure it does not panic and
	// the histogram is registered.
	mfs, err := m.registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	var found *dto.MetricFamily
	for _, mf := range mfs {
		if mf.GetName() == "streambridge_publish_latency_seconds" {
			found = mf
		}
	}
	if found == nil {
		t.Fatal("streambridge_publish_latency_seconds not registered")
	}
	if found.GetType() != dto.MetricType_HISTOGRAM {
		t.Fatalf("expected histogram, got %v", found.GetType())
	}
}
