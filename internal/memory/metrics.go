package memory

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics holds the memory subsystem's Prometheus metrics. All labels are
// low-cardinality: agent_id/run_id are deliberately excluded (the worker's
// Metrics package set this precedent — agent_id would be high-cardinality). A
// nil Metrics is safe: every method no-ops, used in unit tests without a
// registry.
//
// The queue_size gauge is updated by the worker (the extractor's RunLoop does
// not own a gauge-pump goroutine here; cmd/worker may add one if desired).
type Metrics struct {
	enqueue       *prometheus.CounterVec // {status}
	extract       *prometheus.CounterVec // {status}
	extractDur    prometheus.Histogram
	queueSize     prometheus.Gauge
	dedupLayer    *prometheus.CounterVec // {layer}
	embeddingCall *prometheus.CounterVec // {model}
	registry      *prometheus.Registry
}

// NewMetrics builds and registers the memory metrics on reg. Pass the worker's
// probe registry so they appear on /metrics. reg may be nil (no-op, for tests).
func NewMetrics(reg *prometheus.Registry) *Metrics {
	m := &Metrics{
		registry: reg,
		enqueue: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "memory_enqueue_total",
			Help: "Memory enqueue attempts, by outcome.",
		}, []string{"status"}),
		extract: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "memory_extract_total",
			Help: "Memory extraction attempts, by outcome (success/skipped/failed).",
		}, []string{"status"}),
		extractDur: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "memory_extract_duration_seconds",
			Help:    "Memory extraction wall-clock duration.",
			Buckets: prometheus.DefBuckets,
		}),
		queueSize: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "memory_queue_size",
			Help: "Current number of members in the memory:queue Sorted Set.",
		}),
		dedupLayer: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "memory_dedup_layer_hits_total",
			Help: "Memory dedup layer hits, by layer (llm/vector/md5).",
		}, []string{"layer"}),
		embeddingCall: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "memory_embedding_calls_total",
			Help: "Embedding API calls, by model.",
		}, []string{"model"}),
	}
	if reg != nil {
		reg.MustRegister(
			m.enqueue, m.extract, m.extractDur, m.queueSize, m.dedupLayer, m.embeddingCall,
		)
	}
	return m
}

// Enqueue records an enqueue outcome (status ∈ success/error).
func (m *Metrics) Enqueue(status string) {
	if m == nil || m.registry == nil {
		return
	}
	m.enqueue.WithLabelValues(status).Inc()
}

// Extract records an extraction outcome (status ∈ success/skipped/failed).
func (m *Metrics) Extract(status string) {
	if m == nil || m.registry == nil {
		return
	}
	m.extract.WithLabelValues(status).Inc()
}

// ExtractDuration observes an extraction's wall-clock duration.
func (m *Metrics) ExtractDuration(d time.Duration) {
	if m == nil || m.registry == nil {
		return
	}
	m.extractDur.Observe(d.Seconds())
}

// SetQueueSize sets the queue_size gauge.
func (m *Metrics) SetQueueSize(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.queueSize.Set(float64(n))
}

// DedupLayer records a dedup-layer hit (layer ∈ llm/vector/md5).
func (m *Metrics) DedupLayer(layer string) {
	if m == nil || m.registry == nil {
		return
	}
	m.dedupLayer.WithLabelValues(layer).Inc()
}

// EmbeddingCall records an embedding API call (model label from the embedder).
func (m *Metrics) EmbeddingCall(model string) {
	if m == nil || m.registry == nil {
		return
	}
	if model == "" {
		model = "unknown"
	}
	m.embeddingCall.WithLabelValues(model).Inc()
}
