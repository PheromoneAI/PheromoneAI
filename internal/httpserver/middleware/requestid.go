// Package middleware holds the shared HTTP middleware chain used by both the
// admin and gateway binaries. The chain order is fixed by the server assembler
// (see internal/httpserver/router.go):
//
//	RequestID → Logging → Metrics → CORS → Recover → BodyLimit → business
//
// Each middleware is self-contained and unit-testable with httptest.
package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/PheromoneAI/pheromoneai/internal/logging"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// requestIDHeader is the header echoed back so a caller can correlate a response
// with the request ID in logs.
const requestIDHeader = "X-Request-Id"

// traceparentHeader is the W3C Trace Context header. v0.1 parses it manually;
// a future OTel bridge (otelgin) will populate the context automatically.
const traceparentHeader = "traceparent"

// RequestID injects a per-request ID (reusing X-Request-Id when present, else a
// fresh UUID v4) into the gin context and response header, and parses the W3C
// traceparent header to attach trace_id/span_id to the logging context. It runs
// first so every downstream log line and error response carries both IDs.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := strings.TrimSpace(c.GetHeader(requestIDHeader))
		if rid == "" {
			rid = uuid.NewString()
		}
		c.Set(httperr.RequestIDKey, rid)
		c.Header(requestIDHeader, rid)

		// Attach trace context to the request context so slog records derived
		// from it (via logging.FromContext) carry trace_id/span_id. Even without
		// OTel, this lets a trace_id string thread through the call chain.
		traceID, spanID := parseTraceparent(c.GetHeader(traceparentHeader))
		if traceID != "" {
			c.Set(httperr.TraceIDKey, traceID)
			ctx := logging.InjectTraceContext(c.Request.Context(), traceID, spanID)
			c.Request = c.Request.WithContext(ctx)
		}

		c.Next()
	}
}

// parseTraceparent extracts trace_id and span_id from a W3C traceparent header
// value of the form `00-{32hex}-{16hex}-{flags}`. It returns empty strings when
// the value is missing or malformed; the middleware treats that as "no trace
// context" rather than an error.
func parseTraceparent(tp string) (traceID, spanID string) {
	tp = strings.TrimSpace(tp)
	if tp == "" {
		return "", ""
	}
	// Format: version-traceid-spanid-flags. We split on "-" and validate the
	// hex lengths so a garbage header cannot inject a bogus trace_id.
	parts := strings.Split(tp, "-")
	if len(parts) != 4 {
		return "", ""
	}
	if len(parts[1]) != 32 || !isHex(parts[1]) {
		return "", ""
	}
	if len(parts[2]) != 16 || !isHex(parts[2]) {
		return "", ""
	}
	return parts[1], parts[2]
}

func isHex(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}
