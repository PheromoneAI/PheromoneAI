package a2a

import "github.com/prometheus/client_golang/prometheus"

// Metrics is the A2A Prometheus instrument surface. The Gateway and Worker each
// register one against their server's private registry (so two servers in one
// test process do not collide). A nil-safe noop implementation (noopMetrics)
// lets unit tests skip the registry.
type Metrics interface {
	// DiscoverCalls increments a2a_discover_calls_total{caller_agent}.
	DiscoverCalls(callerAgent string)
	// TaskCompleted increments a2a_tasks_total{caller_agent, target_agent,
	// wait_mode, status} and observes a2a_task_duration_seconds{target_agent}.
	TaskCompleted(callerAgent, targetAgent, waitMode, status string, durationSeconds float64)
	// CallLatency observes a2a_call_latency_seconds{wait_mode}.
	CallLatency(waitMode string, seconds float64)
	// SessionActive sets a2a_session_active (current inflight a2a sessions).
	SessionActive(delta int)
}

// noopMetrics is the nil-safe no-op implementation (unit tests).
type noopMetrics struct{}

func (noopMetrics) DiscoverCalls(string)                                  {}
func (noopMetrics) TaskCompleted(string, string, string, string, float64) {}
func (noopMetrics) CallLatency(string, float64)                           {}
func (noopMetrics) SessionActive(int)                                     {}

// NoopMetrics returns a nil-safe no-op Metrics (unit tests + nil guards).
func NoopMetrics() Metrics { return noopMetrics{} }

// promMetrics is the real Prometheus-backed implementation.
type promMetrics struct {
	discover   *prometheus.CounterVec
	tasks      *prometheus.CounterVec
	duration   *prometheus.HistogramVec
	latency    *prometheus.HistogramVec
	sessions   prometheus.Gauge
	registry   *prometheus.Registry
	sessionVal int
}

// NewMetrics builds and registers the A2A instruments on reg. reg may be nil
// (noop, used in unit tests that do not spin up a registry).
func NewMetrics(reg *prometheus.Registry) Metrics {
	if reg == nil {
		return noopMetrics{}
	}
	m := &promMetrics{
		discover: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "a2a_discover_calls_total",
			Help: "A2A discover_agents invocations, by caller agent.",
		}, []string{"caller_agent"}),
		tasks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "a2a_tasks_total",
			Help: "A2A tasks completed, by caller/target/wait_mode/status.",
		}, []string{"caller_agent", "target_agent", "wait_mode", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "a2a_task_duration_seconds",
			Help:    "A2A task wall-clock duration, by target agent.",
			Buckets: prometheus.DefBuckets,
		}, []string{"target_agent"}),
		latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "a2a_call_latency_seconds",
			Help:    "A2A a2a_call tool latency, by wait_mode.",
			Buckets: prometheus.DefBuckets,
		}, []string{"wait_mode"}),
		sessions: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "a2a_session_active",
			Help: "Current inflight A2A sessions (synchronous waits).",
		}),
		registry: reg,
	}
	reg.MustRegister(m.discover, m.tasks, m.duration, m.latency, m.sessions)
	return m
}

func (m *promMetrics) DiscoverCalls(callerAgent string) {
	if m.registry == nil {
		return
	}
	m.discover.WithLabelValues(callerAgent).Inc()
}

func (m *promMetrics) TaskCompleted(callerAgent, targetAgent, waitMode, status string, durationSeconds float64) {
	if m.registry == nil {
		return
	}
	m.tasks.WithLabelValues(callerAgent, targetAgent, waitMode, status).Inc()
	m.duration.WithLabelValues(targetAgent).Observe(durationSeconds)
}

func (m *promMetrics) CallLatency(waitMode string, seconds float64) {
	if m.registry == nil {
		return
	}
	m.latency.WithLabelValues(waitMode).Observe(seconds)
}

func (m *promMetrics) SessionActive(delta int) {
	if m.registry == nil {
		return
	}
	m.sessionVal += delta
	m.sessions.Set(float64(m.sessionVal))
}
