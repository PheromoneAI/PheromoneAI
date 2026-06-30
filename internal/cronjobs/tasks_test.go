package cronjobs

import (
	"context"
	"errors"
	"testing"

	"github.com/pgvector/pgvector-go"
	"github.com/prometheus/client_golang/prometheus"
)

// ============ agent_purge ============

// Scenario: 30 天前软删 Agent → 物理清理 + metric。
func TestAgentPurge_PurgesSoftDeleted(t *testing.T) {
	store := &fakeStore{
		purgeableAgentsResult: []string{"agent-1", "agent-2"},
		purgeAgentResult:      PurgeAgentResult{PurgedRuns: 3, PurgedMemories: 5},
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := agentPurgeTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.purgeAgentIDs) != 2 {
		t.Fatalf("PurgeAgent should be called twice, got %d", len(store.purgeAgentIDs))
	}
	if got := counterValue(t, reg, "cronjob_agents_purged_total"); got != 2 {
		t.Errorf("cronjob_agents_purged_total = %v, want 2", got)
	}
}

// Scenario: 无候选 → 0 行，metric 不增。
func TestAgentPurge_NoCandidates(t *testing.T) {
	store := &fakeStore{purgeableAgentsResult: nil}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := agentPurgeTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterValue(t, reg, "cronjob_agents_purged_total"); got != 0 {
		t.Errorf("cronjob_agents_purged_total = %v, want 0", got)
	}
}

// Scenario: PurgeAgent 错误 → 透传，任务 fail。
func TestAgentPurge_PurgeErrorPropagates(t *testing.T) {
	purgeErr := errors.New("tx aborted")
	store := &fakeStore{
		purgeableAgentsResult: []string{"agent-1"},
		purgeAgentErr:         purgeErr,
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := agentPurgeTask(context.Background(), store, cfg(), m); !errors.Is(err, purgeErr) {
		t.Fatalf("expected purge error to propagate, got %v", err)
	}
}

// ============ team_purge ============

// Scenario: 30 天前软删 Team + 无 agents → 删 + metric。
func TestTeamPurge_PurgesSoftDeleted(t *testing.T) {
	store := &fakeStore{purgeTeamsResult: []string{"team-1", "team-2", "team-3"}}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := teamPurgeTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.purgeTeamsDays) != 1 || store.purgeTeamsDays[0] != 30 {
		t.Fatalf("PurgeSoftDeletedTeams days=30, got %v", store.purgeTeamsDays)
	}
	if got := counterValue(t, reg, "cronjob_teams_purged_total"); got != 3 {
		t.Errorf("cronjob_teams_purged_total = %v, want 3", got)
	}
}

// Scenario: store 错误透传。
func TestTeamPurge_ErrorPropagates(t *testing.T) {
	teamErr := errors.New("db down")
	store := &fakeStore{purgeTeamsErr: teamErr}
	if err := teamPurgeTask(context.Background(), store, cfg(), NewMetrics(prometheus.NewRegistry())); !errors.Is(err, teamErr) {
		t.Fatalf("expected error, got %v", err)
	}
}

// ============ memory_retention ============

// Scenario: 200 条 fact → 100 上限 → 选出 100 个 over-cap id → 删除 + metric reason=count。
func TestMemoryRetention_CountCap(t *testing.T) {
	overCap := make([]int64, 100)
	for i := range overCap {
		overCap[i] = int64(i + 1)
	}
	store := &fakeStore{
		pruneByCountResult: overCap,
		// age + expired return nil → no metric for those
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := memoryRetentionTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deleteMemoriesIDs) != 1 || len(store.deleteMemoriesIDs[0]) != 100 {
		t.Fatalf("DeleteMemoriesByIDs should be called once with 100 ids, got %v", store.deleteMemoriesIDs)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "count"); got != 100 {
		t.Errorf("pruned{reason=count} = %v, want 100", got)
	}
}

// Scenario: 三步都命中 → count/age/explicit 各计 metric。
func TestMemoryRetention_AllThreeSteps(t *testing.T) {
	store := &fakeStore{
		pruneByCountResult: []int64{1, 2},
		pruneByAgeResult:   []int64{3, 4, 5},
		pruneExpiredResult: []int64{6},
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := memoryRetentionTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "count"); got != 2 {
		t.Errorf("pruned{count} = %v, want 2", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "age"); got != 3 {
		t.Errorf("pruned{age} = %v, want 3", got)
	}
	if got := counterLabelValue(t, reg, "cronjob_memories_pruned_total", "reason", "explicit"); got != 1 {
		t.Errorf("pruned{explicit} = %v, want 1", got)
	}
}

// ============ memory_vector_dedup ============

func vec(values ...float32) pgvector.Vector { return pgvector.NewVector(values) }

// Scenario: 相似 fact 对（similarity > 0.95）→ 删 confidence 低的。
func TestMemoryVectorDedup_RemovesLowerConfidenceDuplicate(t *testing.T) {
	// 两个相同向量 → similarity=1.0 > 0.95；保留 confidence 0.9，删 0.5。
	store := &fakeStore{
		distinctUserAgentResult: []UserAgent{{UID: "u1", AgentID: "a1"}},
		factPairsByUserAgent: map[string][]FactPair{
			"u1\x00a1": {
				{ID: 1, Embedding: vec(1, 0, 0), Confidence: 0.9},
				{ID: 2, Embedding: vec(1, 0, 0), Confidence: 0.5},
			},
		},
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := memoryVectorDedupTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deletedMemoryIDs) != 1 || store.deletedMemoryIDs[0] != 2 {
		t.Fatalf("should delete id=2 (lower confidence), got %v", store.deletedMemoryIDs)
	}
	if got := counterValue(t, reg, "cronjob_memory_dedup_removed_total"); got != 1 {
		t.Errorf("dedup_removed = %v, want 1", got)
	}
}

// Scenario: 不相似（similarity ≤ threshold）→ 不删。
func TestMemoryVectorDedup_KeepsDissimilar(t *testing.T) {
	// 正交向量 similarity=0 ≤ 0.95。
	store := &fakeStore{
		distinctUserAgentResult: []UserAgent{{UID: "u1", AgentID: "a1"}},
		factPairsByUserAgent: map[string][]FactPair{
			"u1\x00a1": {
				{ID: 1, Embedding: vec(1, 0), Confidence: 0.5},
				{ID: 2, Embedding: vec(0, 1), Confidence: 0.5},
			},
		},
	}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := memoryVectorDedupTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deletedMemoryIDs) != 0 {
		t.Fatalf("should delete nothing, got %v", store.deletedMemoryIDs)
	}
}

// Scenario: confidence 相等 → 删 id 大的（确定性）。
func TestMemoryVectorDedup_TieBreaksByLargerID(t *testing.T) {
	store := &fakeStore{
		distinctUserAgentResult: []UserAgent{{UID: "u1", AgentID: "a1"}},
		factPairsByUserAgent: map[string][]FactPair{
			"u1\x00a1": {
				{ID: 10, Embedding: vec(1, 0), Confidence: 0.5},
				{ID: 20, Embedding: vec(1, 0), Confidence: 0.5},
			},
		},
	}
	if err := memoryVectorDedupTask(context.Background(), store, cfg(), NewMetrics(prometheus.NewRegistry())); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deletedMemoryIDs) != 1 || store.deletedMemoryIDs[0] != 20 {
		t.Fatalf("tie should delete larger id=20, got %v", store.deletedMemoryIDs)
	}
}

// Scenario: cosineSimilarity 纯函数（表驱动）。
func TestCosineSimilarity(t *testing.T) {
	cases := []struct {
		name string
		a, b []float32
		want float64
	}{
		{"identical", []float32{1, 2, 3}, []float32{1, 2, 3}, 1.0},
		{"orthogonal", []float32{1, 0}, []float32{0, 1}, 0},
		{"opposite", []float32{1, 0}, []float32{-1, 0}, -1.0},
		{"zero-vector", []float32{0, 0}, []float32{1, 1}, 0},
		{"mismatched-len", []float32{1}, []float32{1, 2}, 0},
		{"empty", []float32{}, []float32{}, 0},
	}
	for _, c := range cases {
		if got := cosineSimilarity(c.a, c.b); absDiff(got, c.want) > 1e-9 {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

// ============ eval_share_cleanup ============

// Scenario: 过期 7 天的删 + metric。
func TestEvalShareCleanup_PurgesExpired(t *testing.T) {
	store := &fakeStore{shareLinksResult: []string{"tok-1", "tok-2"}}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := evalShareCleanupTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.shareLinksDays) != 1 || store.shareLinksDays[0] != 7 {
		t.Fatalf("PurgeExpiredShareLinks days=7, got %v", store.shareLinksDays)
	}
	if got := counterValue(t, reg, "cronjob_share_links_purged_total"); got != 2 {
		t.Errorf("share_links_purged = %v, want 2", got)
	}
}

// Scenario: 无过期 → 不删。
func TestEvalShareCleanup_NoneExpired(t *testing.T) {
	store := &fakeStore{shareLinksResult: nil}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := evalShareCleanupTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterValue(t, reg, "cronjob_share_links_purged_total"); got != 0 {
		t.Errorf("share_links_purged = %v, want 0", got)
	}
}

// ============ a2a_session_gc ============

// Scenario: 30 天未更新 a2a session → 删 checkpoints + metric；runs 不动。
func TestA2ASessionGC_ClearsCheckpoints(t *testing.T) {
	store := &fakeStore{staleA2ASessionsResult: []string{"a2a-session-1", "a2a-session-2"}}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := a2aSessionGCTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.deletedCheckpoints) != 2 {
		t.Fatalf("DeleteCheckpoint should be called twice, got %d", len(store.deletedCheckpoints))
	}
	if got := counterValue(t, reg, "cronjob_a2a_sessions_cleared_total"); got != 2 {
		t.Errorf("a2a_sessions_cleared = %v, want 2", got)
	}
}

// Scenario: 无 stale session → 不删。
func TestA2ASessionGC_NoneStale(t *testing.T) {
	store := &fakeStore{staleA2ASessionsResult: nil}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := a2aSessionGCTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterValue(t, reg, "cronjob_a2a_sessions_cleared_total"); got != 0 {
		t.Errorf("a2a_sessions_cleared = %v, want 0", got)
	}
}

// Scenario: DeleteCheckpoint 错误透传。
func TestA2ASessionGC_DeleteErrorPropagates(t *testing.T) {
	cpErr := errors.New("checkpoint delete failed")
	store := &fakeStore{
		staleA2ASessionsResult: []string{"a2a-session-1"},
		deleteCheckpointErr:    cpErr,
	}
	if err := a2aSessionGCTask(context.Background(), store, cfg(), NewMetrics(prometheus.NewRegistry())); !errors.Is(err, cpErr) {
		t.Fatalf("expected checkpoint delete error, got %v", err)
	}
}
