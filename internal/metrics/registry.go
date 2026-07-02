// Package metrics provides the shared Prometheus registry helpers and the
// Pushgateway integration used by the pheromoneai binaries.
//
// Each long-running process (admin / gateway / worker) already owns a private
// *prometheus.Registry — created in internal/httpserver.Server and
// internal/worker.ProbeServer — and the business packages (a2a / eval / memory
// / ratelimit / streambridge / worker) register their collectors directly onto
// those process registries via Server.Registry() / ProbeServer.Registry().
//
// This package therefore does NOT replace those registries. It offers:
//
//   - DefaultRegistry: a convenience registry for short-lived processes
//     (cronjobs) that have no long-running /metrics endpoint and instead push
//     once to Pushgateway before exiting.
//   - NewCounter / NewHistogram / NewGauge: small constructors so future
//     metrics (e.g. cronjob metrics) follow one naming/label convention.
//   - MustRegisterStandard: registers the Go runtime + process collectors that
//     give operators baseline visibility (goroutines / heap / GC). The worker
//     probe server already registers these; admin/gateway register them via
//     this helper so every process exposes the same baseline set.
//
// Reusing DefaultRegistry for an already-registered collector panics, so
// existing process registries MUST keep using their own — do not migrate them
// onto DefaultRegistry.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// DefaultRegistry is the registry used by short-lived processes (cronjobs).
// Long-running processes keep their private registries (Server.Registry /
// ProbeServer.Registry); this one is for cronjobs that push to Pushgateway
// once on exit and have no scrape endpoint.
var DefaultRegistry = prometheus.NewRegistry()

// MustRegisterStandard registers the Go runtime and process collectors on reg.
// Every process exposes the same baseline set (goroutines / heap / GC / FD /
// CPU). The worker probe server registers these inline; admin/gateway call
// this helper from their setup so the set is identical across processes.
// It is safe to call once per registry; calling twice panics (duplicate
// collector registration), matching prometheus.MustRegister semantics.
func MustRegisterStandard(reg *prometheus.Registry) {
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
}

// NewCounter builds and registers a label-less Counter on reg. It panics on a
// name collision (duplicate registration), matching prometheus.MustRegister.
// Use NewCounterVec when labels vary per observation.
func NewCounter(reg *prometheus.Registry, name, help string) prometheus.Counter {
	c := prometheus.NewCounter(prometheus.CounterOpts{
		Name: name,
		Help: help,
	})
	reg.MustRegister(c)
	return c
}

// NewCounterVec builds and registers a CounterVec on reg.
func NewCounterVec(reg *prometheus.Registry, name, help string, labelNames []string) *prometheus.CounterVec {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: name,
		Help: help,
	}, labelNames)
	reg.MustRegister(c)
	return c
}

// NewGauge builds and registers a Gauge on reg.
func NewGauge(reg *prometheus.Registry, name, help string) prometheus.Gauge {
	g := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: name,
		Help: help,
	})
	reg.MustRegister(g)
	return g
}

// NewGaugeVec builds and registers a GaugeVec on reg.
func NewGaugeVec(reg *prometheus.Registry, name, help string, labelNames []string) *prometheus.GaugeVec {
	g := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: name,
		Help: help,
	}, labelNames)
	reg.MustRegister(g)
	return g
}

// NewHistogram builds and registers a Histogram on reg with the given buckets.
func NewHistogram(reg *prometheus.Registry, name, help string, buckets []float64) prometheus.Histogram {
	h := prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    name,
		Help:    help,
		Buckets: buckets,
	})
	reg.MustRegister(h)
	return h
}

// NewHistogramVec builds and registers a HistogramVec on reg with the given
// buckets and label names.
func NewHistogramVec(reg *prometheus.Registry, name, help string, buckets []float64, labelNames []string) *prometheus.HistogramVec {
	h := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    name,
		Help:    help,
		Buckets: buckets,
	}, labelNames)
	reg.MustRegister(h)
	return h
}
