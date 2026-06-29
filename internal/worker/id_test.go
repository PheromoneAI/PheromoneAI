package worker

import (
	"os"
	"strings"
	"testing"
)

// Scenario: HOSTNAME 非空 → workerID = HOSTNAME（K8s Pod 名）。
func TestWorkerID_HostnameEnv(t *testing.T) {
	os.Setenv("HOSTNAME", "worker-pod-abc-123")
	defer os.Unsetenv("HOSTNAME")
	if id := WorkerID(); id != "worker-pod-abc-123" {
		t.Fatalf("WorkerID = %q, want worker-pod-abc-123", id)
	}
}

// Scenario: HOSTNAME 空 → hostname-pid 兜底（本地/非 K8s）。
func TestWorkerID_Fallback(t *testing.T) {
	os.Unsetenv("HOSTNAME")
	id := WorkerID()
	if id == "" {
		t.Fatal("WorkerID empty")
	}
	// Should contain a dash and a numeric pid suffix.
	if !strings.Contains(id, "-") {
		t.Fatalf("WorkerID %q should contain hostname-pid separator", id)
	}
}

// Scenario: 同一进程内多次调用返回相同值（进程级唯一）。
func TestWorkerID_StableWithinProcess(t *testing.T) {
	os.Unsetenv("HOSTNAME")
	a, b := WorkerID(), WorkerID()
	if a != b {
		t.Fatalf("WorkerID not stable: %q vs %q", a, b)
	}
}
