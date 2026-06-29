package streambridge

import (
	"github.com/prometheus/client_golang/prometheus"
)

// publishLatencyBuckets bounds the publish-latency histogram. Stream flushes are
// sub-millisecond when Redis is local; the upper buckets catch a degraded
// Redis without saturating the series count.
var publishLatencyBuckets = []float64{
	0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5,
}

// Metrics holds the five StreamBridge Prometheus instruments. They register
// against a caller-supplied registry (the worker probe / gateway server private
// registry) so two servers in one process do not collide. All labels are
// low-cardinality (event_type ∈ 7 values; no run_id/agent_id — those would blow
// up the series count and belong in Loki logs instead).
type Metrics struct {
	registry *prometheus.Registry

	publishTotal      *prometheus.CounterVec
	publishLatency    prometheus.Histogram
	subscribeActive   prometheus.Gauge
	bufferSize        prometheus.Gauge
	redisDisconnected prometheus.Counter
}

// NewMetrics constructs the instruments and registers them on reg. It returns
// an error (rather than panicking) so a duplicate-registration in tests fails
// the test loudly instead of crashing the process.
func NewMetrics(reg *prometheus.Registry) (*Metrics, error) {
	m := &Metrics{
		registry: reg,
		publishTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "streambridge_publish_total",
			Help: "Total events published through the StreamBridge, by event type.",
		}, []string{"event_type"}),
		publishLatency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "streambridge_publish_latency_seconds",
			Help:    "Time a flush spent in the Redis pipeline.",
			Buckets: publishLatencyBuckets,
		}),
		subscribeActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "streambridge_subscribe_active",
			Help: "Active Subscribe connections (one per SSE client).",
		}),
		bufferSize: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "streambridge_buffer_size",
			Help: "Total events buffered across all runs in the EventBatcher.",
		}),
		redisDisconnected: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "streambridge_redis_disconnected_seconds_total",
			Help: "Cumulative seconds the bridge observed Redis as unreachable. " +
				"Alert when >60 over 5m (Redis down).",
		}),
	}
	if err := reg.Register(m.publishTotal); err != nil {
		return nil, err
	}
	if err := reg.Register(m.publishLatency); err != nil {
		return nil, err
	}
	if err := reg.Register(m.subscribeActive); err != nil {
		return nil, err
	}
	if err := reg.Register(m.bufferSize); err != nil {
		return nil, err
	}
	if err := reg.Register(m.redisDisconnected); err != nil {
		return nil, err
	}
	return m, nil
}

// IncPublish counts one published event of the given type.
func (m *Metrics) IncPublish(eventType string) {
	if m == nil {
		return
	}
	m.publishTotal.WithLabelValues(eventType).Inc()
}

// ObservePublishLatency records a flush's Redis round-trip in seconds.
func (m *Metrics) ObservePublishLatency(seconds float64) {
	if m == nil {
		return
	}
	m.publishLatency.Observe(seconds)
}

// IncSubscribeActive / DecSubscribeActive track the live SSE connection count.
func (m *Metrics) IncSubscribeActive() {
	if m == nil {
		return
	}
	m.subscribeActive.Inc()
}
func (m *Metrics) DecSubscribeActive() {
	if m == nil {
		return
	}
	m.subscribeActive.Dec()
}

// SetBufferSize reports the current total buffered event count (across runs).
func (m *Metrics) SetBufferSize(n int) {
	if m == nil {
		return
	}
	m.bufferSize.Set(float64(n))
}

// IncRedisDisconnected marks one observed second of Redis unreachability.
func (m *Metrics) IncRedisDisconnected() {
	if m == nil {
		return
	}
	m.redisDisconnected.Inc()
}
