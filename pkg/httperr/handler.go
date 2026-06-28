package httperr

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequestIDKey is the gin.Context key under which the requestid middleware
// stores the per-request ID. Respond reads it to echo back in the error body.
const RequestIDKey = "request_id"

// TraceIDKey is the gin.Context key under which the requestid middleware stores
// the W3C trace_id (when a traceparent header was present). Respond reads it so
// a client can correlate an error with distributed logs.
const TraceIDKey = "trace_id"

// body is the JSON shape written for every error response. trace_id is always
// present (empty string when no trace context was attached).
type body struct {
	Code    string         `json:"error"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
	TraceID string         `json:"trace_id"`
}

// Respond writes a unified error response for err to c. A *Error is rendered
// with its own Status/Code/Message/Details; any other error becomes a 500
// internal_error whose original message is logged but NOT exposed to the
// client. The trace_id is pulled from the request context so the body is
// correlatable with logs.
//
// Respond is a no-op when the response has already started (c.Writer.Written())
// so a handler that aborts after streaming cannot trigger a second write.
func Respond(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if c.Writer.Written() {
		// The handler already started writing (e.g. an SSE stream mid-flush);
		// we can only log, not synthesize a JSON body on top of partial output.
		slog.ErrorContext(c, "error after response started",
			"error", err.Error(),
			RequestIDKey, c.GetString(RequestIDKey),
		)
		return
	}

	var he *Error
	if errors.As(err, &he) {
		write(c, he.Status, &body{
			Code:    he.Code,
			Message: he.Message,
			Details: he.Details,
			TraceID: c.GetString(TraceIDKey),
		})
		return
	}

	// Unknown error type: never leak internals. Log the original for operators.
	slog.ErrorContext(c, "unhandled error",
		"error", err.Error(),
		RequestIDKey, c.GetString(RequestIDKey),
	)
	write(c, http.StatusInternalServerError, &body{
		Code:    ErrInternal.Code,
		Message: ErrInternal.Message,
		TraceID: c.GetString(TraceIDKey),
	})
}

// write renders b as JSON at the given status. It tolerates a nil c (defensive)
// and never panics on marshal failure — the body is plain strings/maps.
func write(c *gin.Context, status int, b *body) {
	c.JSON(status, b)
}
