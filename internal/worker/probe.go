// Package worker holds the worker binary's runtime: the eino execution engine
// pool (added by add-worker-with-eino) and the lightweight probe server defined
// here. The worker has NO business HTTP entry point — only /health, /ready, and
// /metrics — so it uses a plain net/http.ServeMux instead of Gin.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/PheromoneAI/pheromoneai/internal/health"
)

// ProbeServer is the worker's lightweight HTTP probe server. It binds to its
// own port (default :8090) and exposes liveness, readiness, and metrics — the
// only HTTP surface the worker has.
type ProbeServer struct {
	addr       string
	deps       health.Deps
	registry   *prometheus.Registry
	httpServer *http.Server
}

// New builds a ProbeServer. deps backs the /ready check; the registry is private
// so the worker's metrics do not collide with another server in the same process
// (relevant in tests).
func New(addr string, deps health.Deps) *ProbeServer {
	registry := prometheus.NewRegistry()
	// Go runtime + process metrics give operators baseline visibility into the
	// worker before the eino-pool metrics land. Business metrics register here
	// too in later proposals.
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	mux := http.NewServeMux()
	ps := &ProbeServer{
		addr:     addr,
		deps:     deps,
		registry: registry,
	}
	mux.HandleFunc("/health", ps.liveness)
	mux.HandleFunc("/ready", ps.readiness)
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	ps.httpServer = &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	return ps
}

// Registry returns the probe server's private Prometheus registry. The worker
// main registers its business metrics (NewMetrics) here so they appear on
// /metrics alongside the Go runtime/process collectors.
func (p *ProbeServer) Registry() *prometheus.Registry {
	return p.registry
}

// Run serves probes until ctx is cancelled, then shuts down. A bind failure
// (port in use) returns immediately — the worker MUST NOT silently fall back to
// another port, per the spec.
func (p *ProbeServer) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		slog.Info("worker probe server listening", "addr", p.addr)
		if err := p.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return p.httpServer.Shutdown(shutdownCtx)
	}
}

// liveness always returns 200; it never checks dependencies.
func (p *ProbeServer) liveness(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// readiness pings PG + Redis via the shared health.Check and returns 200 or 503.
func (p *ProbeServer) readiness(w http.ResponseWriter, r *http.Request) {
	res, ok := health.Check(r.Context(), p.deps)
	w.Header().Set("Content-Type", "application/json")
	if ok {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(res)
}
