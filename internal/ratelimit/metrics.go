package ratelimit

import (
	"github.com/prometheus/client_golang/prometheus"
)

// PromMetrics is the Prometheus implementation of the Metrics interface. It
// registers the 5 spec metrics on the given registry:
//   - agent_quota_breach_total{agent_id, dimension}      (Counter)
//   - agent_quota_tokens_used{agent_id, window}          (Gauge)
//   - agent_quota_rpm_current{agent_id}                  (Gauge)
//   - agent_quota_check_duration_seconds                 (Histogram)
//   - agent_quota_redis_errors_total{operation}          (Counter)
//
// The breach/redisError/checkDuration metrics are driven by the middleware +
// reconciler (Metrics interface). The two gauges are set opportunistically by
// the usage endpoint / reconciler (SetTokensUsed, SetRPMCurrent); they default
// to 0 until first set.
type PromMetrics struct {
	breachTotal   *prometheus.CounterVec
	tokensUsed    *prometheus.GaugeVec
	rpmCurrent    *prometheus.GaugeVec
	checkDuration prometheus.Histogram
	redisErrors   *prometheus.CounterVec
}

// NewPromMetrics constructs the quota metrics. reg may be nil — use Register to
// attach them to a registry later (the gateway builds the metrics before the
// httpserver's registry exists, then registers inside the mount closure).
func NewPromMetrics(reg *prometheus.Registry) *PromMetrics {
	m := &PromMetrics{
		breachTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_quota_breach_total",
			Help: "Quota limit breaches by agent and dimension.",
		}, []string{"agent_id", "dimension"}),
		tokensUsed: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_quota_tokens_used",
			Help: "Current token counter by agent and window.",
		}, []string{"agent_id", "window"}),
		rpmCurrent: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_quota_rpm_current",
			Help: "Current-minute RPM by agent.",
		}, []string{"agent_id"}),
		checkDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "agent_quota_check_duration_seconds",
			Help:    "QuotaMiddleware check wall-clock duration.",
			Buckets: prometheus.DefBuckets,
		}),
		redisErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_quota_redis_errors_total",
			Help: "Redis operation failures by operation name.",
		}, []string{"operation"}),
	}
	if reg != nil {
		m.Register(reg)
	}
	return m
}

// Register attaches all quota metrics to reg (idempotent per reg).
func (m *PromMetrics) Register(reg *prometheus.Registry) {
	if m == nil || reg == nil {
		return
	}
	reg.MustRegister(m.breachTotal, m.tokensUsed, m.rpmCurrent, m.checkDuration, m.redisErrors)
}

// Breach implements Metrics.
func (m *PromMetrics) Breach(agentID, dimension string) {
	if m == nil {
		return
	}
	m.breachTotal.WithLabelValues(agentID, dimension).Inc()
}

// RedisError implements Metrics.
func (m *PromMetrics) RedisError(operation string) {
	if m == nil {
		return
	}
	m.redisErrors.WithLabelValues(operation).Inc()
}

// CheckDuration implements Metrics.
func (m *PromMetrics) CheckDuration(seconds float64) {
	if m == nil {
		return
	}
	m.checkDuration.Observe(seconds)
}

// SetTokensUsed sets the tokens-used gauge (called by the usage endpoint +
// reconciler when they observe the current counter).
func (m *PromMetrics) SetTokensUsed(agentID string, window Window, v int64) {
	if m == nil {
		return
	}
	m.tokensUsed.WithLabelValues(agentID, string(window)).Set(float64(v))
}

// SetRPMCurrent sets the current-RPM gauge (called by the usage endpoint).
func (m *PromMetrics) SetRPMCurrent(agentID string, v int64) {
	if m == nil {
		return
	}
	m.rpmCurrent.WithLabelValues(agentID).Set(float64(v))
}

var _ Metrics = (*PromMetrics)(nil)
