package ratelimit

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
)

// ReconcileInput is what the Worker passes to the Reconciler after a run
// reaches a terminal state. It carries the fields the reconciler needs without
// importing the worker package (avoids worker↔ratelimit cycle): the agent +
// window + pre-allocation come from runs.metadata_json (the Gateway wrote them),
// TotalTokens + Status come from the runner's finishRun accounting.
type ReconcileInput struct {
	AgentID      string
	Status       string // success / failed / cancelled / timeout
	TotalTokens  int64
	MetadataJSON []byte
}

// Reconciler corrects the Gateway's token pre-allocation against the real run
// usage (design §"核账 delta 算法"). It runs on the Worker side, called from
// Runner.finishRun after the terminal row is written.
type Reconciler struct {
	counter *RedisCounter
	metrics Metrics
	logger  *slog.Logger
	nowFunc func() time.Time
}

// NewReconciler builds a Reconciler. metrics may be nil (noop); logger may be
// nil (slog.Default()).
func NewReconciler(counter *RedisCounter, metrics Metrics, logger *slog.Logger) *Reconciler {
	if metrics == nil {
		metrics = noopMetrics{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Reconciler{counter: counter, metrics: metrics, logger: logger, nowFunc: time.Now}
}

// runMetadata is the subset of runs.metadata_json the reconciler reads.
type runMetadata struct {
	Sandbox             bool     `json:"sandbox"`
	Eval                bool     `json:"eval"`
	TokenPreallocated   *int64   `json:"token_preallocated"`
	QuotaWindow         string   `json:"quota_window"`
	QuotaWarnDimensions []string `json:"quota_warn_dimensions"`
}

// Reconcile applies the token correction for a finished run. It is best-effort:
// any Redis failure is logged + metric'd and does NOT block the Worker main
// flow (spec "核账失败容忍"). Runs without a pre-allocation (sandbox/eval, or a
// fail-open Gateway that left token_preallocated unset) are skipped.
func (r *Reconciler) Reconcile(ctx context.Context, in ReconcileInput) {
	var meta runMetadata
	if len(in.MetadataJSON) > 0 {
		if err := json.Unmarshal(in.MetadataJSON, &meta); err != nil {
			// Malformed metadata: nothing to reconcile, but warn for visibility.
			r.logger.Warn("token_reconcile_metadata_unmarshal_failed",
				"run_agent_id", in.AgentID, "error", err)
			return
		}
	}

	// Sandbox / eval runs never went through QuotaMiddleware → skip.
	if meta.Sandbox || meta.Eval {
		return
	}
	// No pre-allocation recorded (Gateway fail-open, or no token limit) → skip.
	if meta.TokenPreallocated == nil {
		return
	}
	preallocated := *meta.TokenPreallocated
	window := Window(meta.QuotaWindow)
	if window == "" {
		window = WindowMonth // safe default; matches agent_quotas default
	}

	var delta int64
	switch in.Status {
	case "success":
		// Correct the pre-allocation to the real usage (delta may be negative).
		delta = in.TotalTokens - preallocated
		if delta == 0 {
			return
		}
		if _, err := r.counter.IncrTokens(ctx, in.AgentID, window, delta, r.nowFunc()); err != nil {
			r.fail(ctx, in, "incr_tokens", err)
		}
	case "failed", "cancelled", "timeout":
		// Full refund of the pre-allocation. Real tokens are still in
		// runs.total_tokens for history; the quota counter just gives them back.
		if preallocated == 0 {
			return
		}
		if err := r.counter.DecrTokens(ctx, in.AgentID, window, preallocated); err != nil {
			r.fail(ctx, in, "decr_tokens_refund", err)
		}
	default:
		// Non-terminal (running/pending/interrupted) — should not reach here, skip.
	}
}

// fail is the shared Redis-error path: metric + warn, no return-up.
func (r *Reconciler) fail(_ context.Context, in ReconcileInput, op string, err error) {
	r.metrics.RedisError(op)
	r.logger.Warn("token_reconcile_failed",
		"agent_id", in.AgentID, "status", in.Status, "operation", op, "error", err)
}

// HasQuotaWarn reports whether the run's metadata carries a soft-limit warn
// (the Worker uses this to decide whether to INSERT a quota_warn run_event).
func HasQuotaWarn(metadataJSON []byte) bool {
	if len(metadataJSON) == 0 {
		return false
	}
	var meta runMetadata
	if err := json.Unmarshal(metadataJSON, &meta); err != nil {
		return false
	}
	return len(meta.QuotaWarnDimensions) > 0
}

// QuotaWarnDimensions returns the soft-limit warn dimensions from metadata, or
// nil if none. The Worker writes these into the quota_warn run_event payload.
func QuotaWarnDimensions(metadataJSON []byte) []string {
	if len(metadataJSON) == 0 {
		return nil
	}
	var meta runMetadata
	if err := json.Unmarshal(metadataJSON, &meta); err != nil {
		return nil
	}
	return meta.QuotaWarnDimensions
}
