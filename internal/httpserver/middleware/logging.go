package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/logging"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Logging records an inbound and an outbound structured log line per request.
// Both lines share the request_id (and trace_id when present) so a single
// request is correlatable in Loki. The request body is NEVER logged — only
// content-length and content-type — so credentials in the body stay out of logs.
//
// instance is the "admin" / "gateway" label used to bucket logs by process.
func Logging(instance string) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		rid := c.GetString(httperr.RequestIDKey)
		tid := c.GetString(httperr.TraceIDKey)

		// Inbound line: who is asking for what. remote_addr and user_agent help
		// diagnose abuse; path is the raw URI (the route template is in metrics).
		logging.L().Info("http_request_started",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"remote_addr", c.ClientIP(),
			"user_agent", c.Request.UserAgent(),
			"content_length", c.Request.ContentLength,
			"content_type", c.ContentType(),
			"instance", instance,
			httperr.RequestIDKey, rid,
			httperr.TraceIDKey, tid,
		)

		c.Next()

		// Outbound line: what happened. latency_ms and bytes_out come from gin's
		// writer stats; status is the final response code.
		latency := time.Since(start)
		logging.L().Info("http_request_completed",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"latency_ms", latency.Milliseconds(),
			"bytes_in", c.Request.ContentLength,
			"bytes_out", c.Writer.Size(),
			"instance", instance,
			httperr.RequestIDKey, rid,
			httperr.TraceIDKey, tid,
		)
	}
}
