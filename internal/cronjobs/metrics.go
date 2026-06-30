package cronjobs

import (
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics holds the cronjobs binary's Prometheus metrics. All labels are
// low-cardinality (task name, terminal status, prune reason) — run_id / agent_id
// are deliberately excluded (high-cardinality, and a short-lived cronjob has no
// single run to label). A nil registry makes every method a no-op so unit tests
// can construct a Metrics without spinning up a registry.
type Metrics struct {
	registry *prometheus.Registry

	runsTotal   *prometheus.CounterVec // {task, status} status∈success/error/skipped
	runDuration *prometheus.HistogramVec

	// Per-task business counters.
	runsReset          prometheus.Counter
	agentsPurged       prometheus.Counter
	teamsPurged        prometheus.Counter
	memoriesPruned     *prometheus.CounterVec // {reason} reason∈count/age/explicit
	memoryDedupRemoved prometheus.Counter
	shareLinksPurged   prometheus.Counter
	a2aSessionsCleared prometheus.Counter
}

// NewMetrics builds and registers the cronjob metrics on reg. Pass the
// cronjobs binary's private registry (created in main) so Pushgateway can
// gather them after the task runs. Pass nil for a no-op Metrics (unit tests).
func NewMetrics(reg *prometheus.Registry) *Metrics {
	m := &Metrics{
		registry: reg,
		runsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cronjob_runs_total",
			Help: "CronJob task executions, by task and terminal status (success/error/skipped).",
		}, []string{"task", "status"}),
		runDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "cronjob_duration_seconds",
			Help:    "CronJob task wall-clock duration, by task.",
			Buckets: prometheus.DefBuckets,
		}, []string{"task"}),
		runsReset: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_runs_reset_total",
			Help: "Stale running runs reset to pending by worker_heartbeat_timeout.",
		}),
		agentsPurged: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_agents_purged_total",
			Help: "Soft-deleted agents physically purged by agent_purge.",
		}),
		teamsPurged: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_teams_purged_total",
			Help: "Soft-deleted teams physically purged by team_purge.",
		}),
		memoriesPruned: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cronjob_memories_pruned_total",
			Help: "Fact memories pruned by memory_retention, by reason (count/age/explicit).",
		}, []string{"reason"}),
		memoryDedupRemoved: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_memory_dedup_removed_total",
			Help: "Near-duplicate fact memories removed by memory_vector_dedup.",
		}),
		shareLinksPurged: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_share_links_purged_total",
			Help: "Expired eval share links purged by eval_share_cleanup.",
		}),
		a2aSessionsCleared: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cronjob_a2a_sessions_cleared_total",
			Help: "A2A session checkpoints cleared by a2a_session_gc.",
		}),
	}
	if reg != nil {
		reg.MustRegister(
			m.runsTotal, m.runDuration,
			m.runsReset, m.agentsPurged, m.teamsPurged, m.memoriesPruned,
			m.memoryDedupRemoved, m.shareLinksPurged, m.a2aSessionsCleared,
		)
	}
	return m
}

// TaskRun records a task's terminal status (success/error) and duration.
func (m *Metrics) TaskRun(task, status string, durationSeconds float64) {
	if m == nil || m.registry == nil {
		return
	}
	m.runsTotal.WithLabelValues(task, status).Inc()
	m.runDuration.WithLabelValues(task).Observe(durationSeconds)
}

// TaskSkipped records that a task did not run because another instance held the
// advisory lock.
func (m *Metrics) TaskSkipped(task string) {
	if m == nil || m.registry == nil {
		return
	}
	m.runsTotal.WithLabelValues(task, "skipped").Inc()
}

// RunsReset records n stale runs reset to pending.
func (m *Metrics) RunsReset(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.runsReset.Add(float64(n))
}

// AgentsPurged records n agents physically purged.
func (m *Metrics) AgentsPurged(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.agentsPurged.Add(float64(n))
}

// TeamsPurged records n teams physically purged.
func (m *Metrics) TeamsPurged(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.teamsPurged.Add(float64(n))
}

// MemoriesPruned records n fact memories pruned for the given reason.
func (m *Metrics) MemoriesPruned(reason string, n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.memoriesPruned.WithLabelValues(reason).Add(float64(n))
}

// MemoryDedupRemoved records n near-duplicate facts removed.
func (m *Metrics) MemoryDedupRemoved(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.memoryDedupRemoved.Add(float64(n))
}

// ShareLinksPurged records n expired share links purged.
func (m *Metrics) ShareLinksPurged(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.shareLinksPurged.Add(float64(n))
}

// A2ASessionsCleared records n a2a session checkpoints cleared.
func (m *Metrics) A2ASessionsCleared(n int) {
	if m == nil || m.registry == nil {
		return
	}
	m.a2aSessionsCleared.Add(float64(n))
}
