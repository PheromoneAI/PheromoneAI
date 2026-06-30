package metrics

import (
	"context"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/push"
)

// PushToGateway pushes every collector registered on reg to the Pushgateway at
// baseURL, grouped under (jobName, instance). It is meant for short-lived
// cronjob processes that finish before Prometheus can scrape them: the cronjob
// runs, registers its metrics on a fresh registry, and pushes once on exit.
//
// baseURL is the Pushgateway address (e.g. "http://pushgateway:9091"). An empty
// baseURL is a no-op (development / simplified deployments without
// Pushgateway) — callers should still log at debug level so the skip is
// traceable.
//
// jobName is the cronjob task name (e.g. "worker_heartbeat_timeout"); instance
// is a stable identifier for this run (the K8s Pod name, or a generated UUID).
//
// A push failure is logged at WARN and the returned error is non-nil, but the
// caller MUST NOT let it affect the task's exit code — losing metrics is
// acceptable for cronjobs (not a correctness path). Callers typically ignore
// the error after logging.
func PushToGateway(ctx context.Context, baseURL, jobName, instance string, reg *prometheus.Registry) error {
	if baseURL == "" {
		slog.Debug("pushgateway_url empty, skipping push", "job", jobName)
		return nil
	}
	if jobName == "" {
		slog.Warn("pushgateway push skipped: empty job name")
		return nil
	}

	err := push.New(baseURL, jobName).
		Grouping("instance", instance).
		Gatherer(reg).
		PushContext(ctx)
	if err != nil {
		slog.Warn("pushgateway_push_failed", "job", jobName, "instance", instance, "error", err)
		return err
	}
	slog.Info("pushgateway_push_ok", "job", jobName, "instance", instance)
	return nil
}
