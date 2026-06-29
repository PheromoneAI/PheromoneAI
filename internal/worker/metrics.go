package worker

import (
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics holds the worker's Prometheus metrics. All labels are low-cardinality
// (status / provider / type / error_class) — agent_id and run_id are
// deliberately excluded per the spec (they would be high-cardinality). A nil
// metric set is safe: the noopMetrics path skips registration, used in unit
// tests that do not spin up a registry.
type Metrics struct {
	tasksCompleted   *prometheus.CounterVec
	taskDuration     prometheus.Histogram
	concurrencyInUse prometheus.Gauge
	heartbeatTs      prometheus.Gauge
	llmTokens        *prometheus.CounterVec
	llmDuration      *prometheus.HistogramVec
	llmErrors        *prometheus.CounterVec
	// cancelViaStream counts cancels delivered by the main XREAD channel.
	cancelViaStream prometheus.Counter
	// cancelViaHeartbeat counts cancels delivered by the heartbeat fallback
	// channel (the main channel missed the signal). A high ratio signals a
	// Stream-channel problem — see add-monitoring-and-helm alert rules.
	cancelViaHeartbeat prometheus.Counter
	registry           *prometheus.Registry
}

// NewMetrics builds and registers the worker metrics on reg. Pass the worker's
// private registry (probe.New) so the metrics appear on /metrics.
func NewMetrics(reg *prometheus.Registry) *Metrics {
	m := &Metrics{
		registry: reg,
		tasksCompleted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "worker_tasks_completed_total",
			Help: "Total worker tasks completed, by terminal status.",
		}, []string{"status"}),
		taskDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "worker_tasks_duration_seconds",
			Help:    "Worker task wall-clock duration.",
			Buckets: prometheus.DefBuckets,
		}),
		concurrencyInUse: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "worker_concurrency_in_use",
			Help: "Currently in-flight worker tasks (semaphore fill).",
		}),
		heartbeatTs: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "worker_heartbeat_timestamp",
			Help: "Unix seconds of the last successful heartbeat.",
		}),
		llmTokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_tokens_total",
			Help: "LLM token usage, by provider and type (input/output).",
		}, []string{"model_provider", "type"}),
		llmDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_request_duration_seconds",
			Help:    "LLM request duration, by provider.",
			Buckets: prometheus.DefBuckets,
		}, []string{"model_provider"}),
		llmErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_errors_total",
			Help: "LLM errors, by provider and error class.",
		}, []string{"model_provider", "error_class"}),
		cancelViaStream: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cancel_via_stream_total",
			Help: "Run cancels delivered by the main Redis Stream (XREAD) channel.",
		}),
		cancelViaHeartbeat: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cancel_via_heartbeat_total",
			Help: "Run cancels delivered by the heartbeat fallback channel (Stream signal missed).",
		}),
	}
	if reg != nil {
		reg.MustRegister(
			m.tasksCompleted, m.taskDuration, m.concurrencyInUse, m.heartbeatTs,
			m.llmTokens, m.llmDuration, m.llmErrors,
			m.cancelViaStream, m.cancelViaHeartbeat,
		)
	}
	return m
}

// noopMetrics returns a Metrics with nil-safe counters (no registry). Used when
// the runner is constructed without a registry (unit tests).
func noopMetrics() *Metrics {
	return NewMetrics(nil)
}

// TaskCompleted records a completed task's terminal status + duration.
func (m *Metrics) TaskCompleted(status string, durationMs int64) {
	if m == nil || m.registry == nil {
		return
	}
	m.tasksCompleted.WithLabelValues(status).Inc()
	m.taskDuration.Observe(float64(durationMs) / 1000)
}

// SetConcurrency sets the in-flight gauge (called by the pool/probe).
func (m *Metrics) SetConcurrency(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.concurrencyInUse.Set(float64(n))
}

// SetHeartbeat sets the last-successful-heartbeat gauge.
func (m *Metrics) SetHeartbeat(unixSec float64) {
	if m == nil || m.registry == nil {
		return
	}
	m.heartbeatTs.Set(unixSec)
}

// LLMTokens records token usage by provider/type.
func (m *Metrics) LLMTokens(provider, typ string, n int64) {
	if m == nil || m.registry == nil {
		return
	}
	m.llmTokens.WithLabelValues(provider, typ).Add(float64(n))
}

// LLMError records an LLM error by provider/class.
func (m *Metrics) LLMError(provider, class string) {
	if m == nil || m.registry == nil {
		return
	}
	m.llmErrors.WithLabelValues(provider, class).Inc()
}

// CancelViaStream records a cancel delivered by the main XREAD channel.
func (m *Metrics) CancelViaStream() {
	if m == nil || m.registry == nil {
		return
	}
	m.cancelViaStream.Inc()
}

// CancelViaHeartbeat records a cancel delivered by the heartbeat fallback
// channel (the main channel missed the Stream entry).
func (m *Metrics) CancelViaHeartbeat() {
	if m == nil || m.registry == nil {
		return
	}
	m.cancelViaHeartbeat.Inc()
}
