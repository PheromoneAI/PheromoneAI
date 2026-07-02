package middleware

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// MaxBytesKey is the gin.Context key storing the configured body cap. Handlers
// that stream large uploads (e.g. Skill ZIP) can read it to branch to a
// dedicated path that raises the limit.
const MaxBytesKey = "max_body_bytes"

// BodyLimit caps the request body at maxBytes via http.MaxBytesReader. A handler
// that reads past the cap receives a *http.MaxBytesError; the convention is to
// attach it with c.Error so this middleware can render the unified 413 response
// after c.Next(). maxBytes <= 0 disables the limit (tests only).
//
// Why a post-Next check rather than pre-emptive 413: HTTP bodies are streamed,
// so the cap is only detectable when a handler reads past it. We surface the
// overflow as a 413 here so every handler gets the behavior for free by calling
// c.Error on its bind/read failure.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(MaxBytesKey, maxBytes)
		if maxBytes > 0 && c.Request != nil && c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}
		c.Next()

		// If the handler already wrote a response (e.g. its own 413), respect it.
		if c.Writer.Written() {
			return
		}
		// Render 413 for any MaxBytesError the handler attached via c.Error.
		for _, e := range c.Errors {
			var mbe *http.MaxBytesError
			if errors.As(e.Err, &mbe) {
				httperr.Respond(c, httperr.New(http.StatusRequestEntityTooLarge, "body_too_large",
					"request body exceeds the configured limit"))
				return
			}
		}
	}
}
