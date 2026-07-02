package middleware

import (
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/logging"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Recover catches panics from any downstream handler, logs the panic value and
// stack trace with the request/trace IDs, and returns a generic 500 so the
// client never sees a stack or internal detail. It sits after Logging so the
// panic is recorded against the same request log context.
//
// instance is the "admin" / "gateway" label for log bucketing.
func Recover(instance string) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				// Capture the stack before anything else mutates goroutine state.
				// Use the request-scoped logger so trace_id (injected onto
				// c.Request.Context() by RequestID) lands on the record; the
				// global slog default would not see gin's context value.
				stack := debug.Stack()
				logging.FromContext(c.Request.Context()).Error("http panic recovered",
					"panic", r,
					"stack", string(stack),
					"instance", instance,
					httperr.RequestIDKey, c.GetString(httperr.RequestIDKey),
					httperr.TraceIDKey, c.GetString(httperr.TraceIDKey),
				)

				// Abort so no further handlers run, then render the generic error.
				c.Abort()
				httperr.Respond(c, httperr.ErrInternal)
			}
		}()
		c.Next()
	}
}
