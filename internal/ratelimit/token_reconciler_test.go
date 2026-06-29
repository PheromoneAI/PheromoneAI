package ratelimit

import (
	"context"
	"encoding/json"
	"testing"

	"log/slog"
)

func newReconciler(f *fakeRedis, m Metrics) *Reconciler {
	return NewReconciler(NewRedisCounter(f), m, slog.New(slog.NewTextHandler(&discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError})))
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func metaJSON(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestReconcile_SuccessDeltaPositive(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000 // pre-allocated already INCR'd by Gateway
	r := newReconciler(f, nil)
	// real usage 1500, preallocated 1000 → delta +500.
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  1500,
		MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000, "quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1500 {
		t.Errorf("tokens = %d, want 1500 (1000 + delta 500)", got)
	}
}

func TestReconcile_SuccessDeltaNegative(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	// real usage 800, preallocated 1000 → delta -200 (refund).
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  800,
		MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000, "quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 800 {
		t.Errorf("tokens = %d, want 800 (1000 + delta -200)", got)
	}
}

func TestReconcile_SuccessDeltaZeroSkips(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	// real == preallocated → no-op (no Redis call).
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  1000,
		MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000, "quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1000 {
		t.Errorf("tokens = %d, want 1000 (unchanged)", got)
	}
}

func TestReconcile_FailedFullRefund(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	for _, status := range []string{"failed", "cancelled", "timeout"} {
		f.values["quota:a1:tokens:month"] = 1000
		r.Reconcile(context.Background(), ReconcileInput{
			AgentID:      "a1",
			Status:       status,
			TotalTokens:  999, // ignored — full refund of preallocated
			MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000, "quota_window": "month"}),
		})
		if got := f.values["quota:a1:tokens:month"]; got != 0 {
			t.Errorf("status=%s tokens = %d, want 0 (full refund)", status, got)
		}
	}
}

func TestReconcile_SandboxSkipped(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  5000,
		MetadataJSON: metaJSON(t, map[string]any{"sandbox": true, "token_preallocated": 1000, "quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1000 {
		t.Errorf("tokens = %d, want 1000 (sandbox skipped)", got)
	}
}

func TestReconcile_EvalSkipped(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  5000,
		MetadataJSON: metaJSON(t, map[string]any{"eval": true, "token_preallocated": 1000, "quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1000 {
		t.Errorf("tokens = %d, want 1000 (eval skipped)", got)
	}
}

func TestReconcile_NoPreallocatedSkipped(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	// Gateway fail-open left token_preallocated unset → no reconcile.
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  5000,
		MetadataJSON: metaJSON(t, map[string]any{"quota_window": "month"}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1000 {
		t.Errorf("tokens = %d, want 1000 (no preallocated → skip)", got)
	}
}

func TestReconcile_RedisErrorDoesNotPanic(t *testing.T) {
	f := newFakeRedis()
	f.incrErr = errFakeRedisDown
	m := &recordingMetrics{}
	r := newReconciler(f, m)
	// Should not panic; should record metric.
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  1500,
		MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000, "quota_window": "month"}),
	})
	if len(m.redisErrors) == 0 {
		t.Error("redisErrors empty, want incr_tokens recorded")
	}
}

func TestReconcile_MalformedMetadataSkipped(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000
	r := newReconciler(f, nil)
	// Malformed JSON → skip (no panic, no change).
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  1500,
		MetadataJSON: []byte(`{not json`),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1000 {
		t.Errorf("tokens = %d, want 1000 (malformed → skip)", got)
	}
}

func TestReconcile_DefaultWindowWhenMissing(t *testing.T) {
	f := newFakeRedis()
	f.values["quota:a1:tokens:month"] = 1000 // default window = month
	r := newReconciler(f, nil)
	// No quota_window in metadata → defaults to month.
	r.Reconcile(context.Background(), ReconcileInput{
		AgentID:      "a1",
		Status:       "success",
		TotalTokens:  1500,
		MetadataJSON: metaJSON(t, map[string]any{"token_preallocated": 1000}),
	})
	if got := f.values["quota:a1:tokens:month"]; got != 1500 {
		t.Errorf("tokens = %d, want 1500 (default month window)", got)
	}
}

func TestHasQuotaWarn(t *testing.T) {
	if HasQuotaWarn(nil) {
		t.Error("nil metadata → false")
	}
	if HasQuotaWarn([]byte(`{}`)) {
		t.Error("empty metadata → false")
	}
	if !HasQuotaWarn(metaJSON(t, map[string]any{"quota_warn_dimensions": []string{"rpm"}})) {
		t.Error("warn dimensions present → true")
	}
}

func TestQuotaWarnDimensions(t *testing.T) {
	got := QuotaWarnDimensions(metaJSON(t, map[string]any{"quota_warn_dimensions": []string{"rpm", "tokens"}}))
	if len(got) != 2 || got[0] != "rpm" || got[1] != "tokens" {
		t.Errorf("got = %v, want [rpm tokens]", got)
	}
}
