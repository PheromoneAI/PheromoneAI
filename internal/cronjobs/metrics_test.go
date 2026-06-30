package cronjobs

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// collectCounter reads a single-label counter's value via the registry. Returns
// the sum across all label values for the given label name.
func counterValue(t *testing.T, reg *prometheus.Registry, name string) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == name {
			var sum float64
			for _, m := range mf.GetMetric() {
				sum += m.GetCounter().GetValue()
			}
			return sum
		}
	}
	return 0
}

// collectLabelValue reads a counter's value for a specific label pair.
func counterLabelValue(t *testing.T, reg *prometheus.Registry, name, label, value string) float64 {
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
				if lp.GetName() == label && lp.GetValue() == value {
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

// Scenario: TaskRun 记录 success 状态 → cronjob_runs_total{task,status=success} +1。
func TestMetrics_TaskRunSuccess(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	m.TaskRun("worker_heartbeat_timeout", "success", 0.5)

	if got := counterLabelValue(t, reg, "cronjob_runs_total", "task", "worker_heartbeat_timeout"); got != 1 {
		t.Errorf("cronjob_runs_total{task=worker_heartbeat_timeout} = %v, want 1", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_runs_total", "status", "success"); got != 1 {
		t.Errorf("cronjob_runs_total{status=success} = %v, want 1", got)
	}
}

// Scenario: TaskSkipped 记录 skipped → cronjob_runs_total{status=skipped} +1。
func TestMetrics_TaskSkipped(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	m.TaskSkipped("agent_purge")

	if got := counterLabelValue(t, reg, "cronjob_runs_total", "status", "skipped"); got != 1 {
		t.Errorf("cronjob_runs_total{status=skipped} = %v, want 1", got)
	}
}

// Scenario: 业务计数器 Inc 工作（runs_reset / agents_purged 等）。
func TestMetrics_BusinessCounters(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	m.RunsReset(5)
	m.AgentsPurged(2)
	m.TeamsPurged(1)
	m.MemoriesPruned("count", 100)
	m.MemoriesPruned("age", 50)
	m.MemoryDedupRemoved(3)
	m.ShareLinksPurged(7)
	m.A2ASessionsCleared(4)

	if got := counterValue(t, reg, "cronjob_runs_reset_total"); got != 5 {
		t.Errorf("cronjob_runs_reset_total = %v, want 5", got)
	}
	if got := counterValue(t, reg, "cronjob_agents_purged_total"); got != 2 {
		t.Errorf("cronjob_agents_purged_total = %v, want 2", got)
	}
	if got := counterValue(t, reg, "cronjob_teams_purged_total"); got != 1 {
		t.Errorf("cronjob_teams_purged_total = %v, want 1", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "count"); got != 100 {
		t.Errorf("cronjob_memories_pruned_total{reason=count} = %v, want 100", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "age"); got != 50 {
		t.Errorf("cronjob_memories_pruned_total{reason=age} = %v, want 50", got)
	}
	if got := counterValue(t, reg, "cronjob_memory_dedup_removed_total"); got != 3 {
		t.Errorf("cronjob_memory_dedup_removed_total = %v, want 3", got)
	}
	if got := counterValue(t, reg, "cronjob_share_links_purged_total"); got != 7 {
		t.Errorf("cronjob_share_links_purged_total = %v, want 7", got)
	}
	if got := counterValue(t, reg, "cronjob_a2a_sessions_cleared_total"); got != 4 {
		t.Errorf("cronjob_a2a_sessions_cleared_total = %v, want 4", got)
	}
}

// Scenario: nil registry → 所有方法 no-op 不 panic（单测用）。
func TestMetrics_NilSafe(t *testing.T) {
	m := NewMetrics(nil)
	m.TaskRun("x", "success", 1)
	m.TaskSkipped("x")
	m.RunsReset(1)
	m.AgentsPurged(1)
	m.TeamsPurged(1)
	m.MemoriesPruned("count", 1)
	m.MemoryDedupRemoved(1)
	m.ShareLinksPurged(1)
	m.A2ASessionsCleared(1)
	// 无 panic 即通过。
}
