package handler

import (
	"time"

	"github.com/gin-gonic/gin"
)

// timeLayout is the timestamp format used in API responses + request bodies.
const timeLayout = time.RFC3339

// respond renders a JSON body; httperr.Respond is used for errors elsewhere.
// nil body + 204 renders an empty body.
func respond(c *gin.Context, status int, body any) {
	if body == nil {
		c.Status(status)
		return
	}
	c.JSON(status, body)
}

// formatTime formats a non-zero time as RFC3339 (UTC); zero → "".
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeLayout)
}

// formatTimePtr formats a *time.Time; nil → "".
func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return formatTime(*t)
}

// parseExpiresAt parses an ISO8601 string into a *time.Time. An empty string
// means "never expire" (nil). An unparseable string yields an error.
func parseExpiresAt(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// scopesOrAll returns the scopes slice, or a sentinel "all" marker when nil
// (NULL scopes = unrestricted). The list response uses this so the frontend can
// distinguish "all scopes" from "no scopes".
func scopesOrAll(scopes []string) []string {
	if scopes == nil {
		return []string{"*"}
	}
	if len(scopes) == 0 {
		return []string{}
	}
	return scopes
}
