package config

import (
	"strings"
	"testing"
)

// validCronjobs returns a CronjobsConfig that passes validateCronjobs.
func validCronjobs() CronjobsConfig {
	return CronjobsConfig{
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
		PushgatewayURL:                "",
	}
}

// Scenario: cronjobs 配置正确 → 所有 component 通过（cronjobs 段对所有 binary 无害）。
func TestValidate_CronjobsOK(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()

	for _, c := range []Component{ComponentAdmin, ComponentGateway, ComponentWorker, ComponentCronjobs} {
		if err := Validate(cfg, c); err != nil {
			t.Errorf("component %s: valid cronjobs config should pass, got: %v", c, err)
		}
	}
}

// Scenario: heartbeat_timeout_seconds 必须 > 0。
func TestValidate_CronjobsHeartbeatPositive(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()
	cfg.Cronjobs.WorkerHeartbeatTimeoutSeconds = 0

	err := Validate(cfg, ComponentCronjobs)
	if err == nil {
		t.Fatal("expected error for heartbeat_timeout_seconds=0, got nil")
	}
	if !strings.Contains(err.Error(), "worker_heartbeat_timeout_seconds") {
		t.Errorf("error %q should mention worker_heartbeat_timeout_seconds", err.Error())
	}
}

// Scenario: batch_size 范围 [1, 10000]。
func TestValidate_CronjobsBatchSizeRange(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()
	cfg.Cronjobs.BatchSize = 0

	if err := Validate(cfg, ComponentCronjobs); err == nil {
		t.Fatal("expected error for batch_size=0, got nil")
	}

	cfg.Cronjobs.BatchSize = 100001
	if err := Validate(cfg, ComponentCronjobs); err == nil {
		t.Fatal("expected error for batch_size>10000, got nil")
	}
}

// Scenario: memory_min_confidence ∈ [0, 1]。
func TestValidate_CronjobsMinConfidenceRange(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()
	cfg.Cronjobs.MemoryMinConfidence = 1.5

	if err := Validate(cfg, ComponentCronjobs); err == nil {
		t.Fatal("expected error for memory_min_confidence>1, got nil")
	}
}

// Scenario: memory_vector_dedup_threshold ∈ [0, 1]。
func TestValidate_CronjobsDedupThresholdRange(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()
	cfg.Cronjobs.MemoryVectorDedupThreshold = -0.1

	if err := Validate(cfg, ComponentCronjobs); err == nil {
		t.Fatal("expected error for memory_vector_dedup_threshold<0, got nil")
	}
}

// Scenario: purge_after_days >= 1（避免误删近期软删行）。
func TestValidate_CronjobsPurgeAfterDaysPositive(t *testing.T) {
	cfg := validBase()
	cfg.Cronjobs = validCronjobs()
	cfg.Cronjobs.AgentPurgeAfterDays = 0

	if err := Validate(cfg, ComponentCronjobs); err == nil {
		t.Fatal("expected error for agent_purge_after_days=0, got nil")
	}
}

// Scenario: cronjobs 默认值由 setDefaults 填充（default.yaml 不含该段时仍生效）。
func TestLoad_CronjobsDefaults(t *testing.T) {
	t.Setenv(EnvEnvVar, "")
	fsys := newMemFS(t)

	cfg, err := Load(ComponentCronjobs, "", fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Cronjobs.WorkerHeartbeatTimeoutSeconds != 30 {
		t.Errorf("worker_heartbeat_timeout_seconds = %d, want 30", cfg.Cronjobs.WorkerHeartbeatTimeoutSeconds)
	}
	if cfg.Cronjobs.BatchSize != 1000 {
		t.Errorf("batch_size = %d, want 1000", cfg.Cronjobs.BatchSize)
	}
	if cfg.Cronjobs.MemoryVectorDedupThreshold != 0.95 {
		t.Errorf("memory_vector_dedup_threshold = %v, want 0.95", cfg.Cronjobs.MemoryVectorDedupThreshold)
	}
	if cfg.Cronjobs.ShareLinkPurgeAfterDays != 7 {
		t.Errorf("share_link_purge_after_days = %d, want 7", cfg.Cronjobs.ShareLinkPurgeAfterDays)
	}
	if cfg.Cronjobs.AgentPurgeAfterDays != 30 {
		t.Errorf("agent_purge_after_days = %d, want 30", cfg.Cronjobs.AgentPurgeAfterDays)
	}
}
