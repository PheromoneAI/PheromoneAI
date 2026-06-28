package middleware

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

// durationBuckets is the histogram bucket set for HTTP request latency. The
// spec mandates these exact boundaries so dashboards across admin/gateway
// compare apples-to-apples.
var durationBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

// Metrics is the per-server Prometheus middleware. It owns two instruments
// (a request counter and a latency histogram) registered against the server's
// private registry, so two servers in one process (e.g. in tests) do not
// collide on metric registration.
type Metrics struct {
	instance string
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewMetrics constructs the middleware instruments and registers them on reg.
// instance ("admin" / "gateway") is baked into every emitted series so Grafana
// can slice by process.
func NewMetrics(reg *prometheus.Registry, instance string) *Metrics {
	m := &Metrics{
		instance: instance,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests by instance, method, route template, and status.",
		}, []string{"instance", "method", "path", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency by instance, method, and route template.",
			Buckets: durationBuckets,
		}, []string{"instance", "method", "path"}),
	}
	reg.MustRegister(m.requests, m.duration)
	return m
}

// Handler returns the gin middleware that observes each request. The path label
// uses the matched route template (c.FullPath()) so /api/agents/:name does not
// explode into one series per agent name; unmatched routes label as "not_found".
func (m *Metrics) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		path := c.FullPath()
		if path == "" {
			path = "not_found"
		}
		status := strconv.Itoa(c.Writer.Status())
		m.requests.WithLabelValues(m.instance, c.Request.Method, path, status).Inc()
		m.duration.WithLabelValues(m.instance, c.Request.Method, path).Observe(time.Since(start).Seconds())
	}
}
