package eval

import (
	"github.com/prometheus/client_golang/prometheus"
)

// newRegistry returns a fresh prometheus registry. Used by tests to isolate
// metric registration; production wires the worker's probe.Registry().
func newRegistry() *prometheus.Registry {
	return prometheus.NewRegistry()
}

// Metrics holds the 5 eval Prometheus metrics. They carry no high-cardinality
// labels (agent_id is the only per-run label and is bounded by the agent count).
type Metrics struct {
	runsTotal       *prometheus.CounterVec
	testCasesTotal  *prometheus.CounterVec
	assertionsTotal *prometheus.CounterVec
	judgeLatency    *prometheus.HistogramVec
	runDuration     *prometheus.HistogramVec
}

// NewMetrics registers the eval metrics on the given registry.
func NewMetrics(reg *prometheus.Registry) *Metrics {
	m := &Metrics{
		runsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "eval_runs_total",
			Help: "Total eval runs by agent and terminal status.",
		}, []string{"agent_id", "status"}),
		testCasesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "eval_test_cases_total",
			Help: "Total eval test cases by agent and outcome status.",
		}, []string{"agent_id", "status"}),
		assertionsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "eval_assertions_total",
			Help: "Total assertions evaluated by type and outcome.",
		}, []string{"type", "status"}),
		judgeLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "eval_judge_latency_seconds",
			Help: "LLM-judge call latency by judge type.",
		}, []string{"type"}),
		runDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "eval_run_duration_seconds",
			Help: "Total eval run wall-clock duration by agent.",
		}, []string{"agent_id"}),
	}
	if reg != nil {
		reg.MustRegister(m.runsTotal, m.testCasesTotal, m.assertionsTotal, m.judgeLatency, m.runDuration)
	}
	return m
}

// incRun increments eval_runs_total.
func (m *Metrics) incRun(agentID, status string) {
	if m == nil {
		return
	}
	m.runsTotal.WithLabelValues(agentID, status).Inc()
}

// incTestCase increments eval_test_cases_total.
func (m *Metrics) incTestCase(agentID, status string) {
	if m == nil {
		return
	}
	m.testCasesTotal.WithLabelValues(agentID, status).Inc()
}

// incAssertion increments eval_assertions_total.
func (m *Metrics) incAssertion(typ, status string) {
	if m == nil {
		return
	}
	m.assertionsTotal.WithLabelValues(typ, status).Inc()
}

// observeRunDuration records a run's wall-clock duration.
func (m *Metrics) observeRunDuration(agentID string, seconds float64) {
	if m == nil {
		return
	}
	m.runDuration.WithLabelValues(agentID).Observe(seconds)
}
