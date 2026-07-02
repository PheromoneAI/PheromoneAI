package cronjobs

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

func cfg() config.CronjobsConfig {
	return config.CronjobsConfig{
		WorkerHeartbeatTimeoutSeconds: 30,
		AgentPurgeAfterDays:           30,
		TeamPurgeAfterDays:            30,
		MemoryMaxPerUserAgent:         100,
		MemoryAgeDays:                 90,
		MemoryMinConfidence:           0.7,
		MemoryVectorDedupThreshold:    0.95,
		ShareLinkPurgeAfterDays:       7,
		A2ASessionGCAfterDays:         30,
		BatchSize:                     1000,
	}
}

// Scenario: 心跳超时 → 重置 running run 为 pending，metric += 影响行数。
func TestHeartbeat_ResetsStaleRuns(t *testing.T) {
	store := &fakeStore{resetStaleResult: []string{"run-1", "run-2", "run-3"}}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	err := heartbeatTask(context.Background(), store, cfg(), m)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.resetStaleSeconds) != 1 || store.resetStaleSeconds[0] != 30 {
		t.Fatalf("ResetStaleRunningRuns should be called once with seconds=30, got %v", store.resetStaleSeconds)
	}
	if got := counterValue(t, reg, "cronjob_runs_reset_total"); got != 3 {
		t.Errorf("cronjob_runs_reset_total = %v, want 3", got)
	}
}

// Scenario: 无超时 run → 0 行，metric 不增（不调用 Add 0）。
func TestHeartbeat_NoStaleRuns(t *testing.T) {
	store := &fakeStore{resetStaleResult: nil}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := heartbeatTask(context.Background(), store, cfg(), m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := counterValue(t, reg, "cronjob_runs_reset_total"); got != 0 {
		t.Errorf("cronjob_runs_reset_total = %v, want 0", got)
	}
}

// Scenario: store 错误透传。
func TestHeartbeat_StoreErrorPropagates(t *testing.T) {
	storeErr := errors.New("db down")
	store := &fakeStore{resetStaleErr: storeErr}
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if err := heartbeatTask(context.Background(), store, cfg(), m); !errors.Is(err, storeErr) {
		t.Fatalf("expected store error to propagate, got %v", err)
	}
}
