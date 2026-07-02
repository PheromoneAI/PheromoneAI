package middleware

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// CORS implements standard CORS handling without gin-contrib/cors (50 lines,
// one fewer dependency). Preflight OPTIONS are answered directly; real requests
// from an allowed origin get the allow-origin/credentials headers and proceed
// to the next handler. Disallowed origins get no CORS headers at all — the
// browser blocks them, and we return no 4xx so the endpoint's existence stays
// 隐蔽 from cross-origin probing.
func CORS(cfg config.CORSConfig) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, o := range cfg.AllowedOrigins {
		allowed[o] = struct{}{}
	}

	methods := strings.Join(cfg.AllowedMethods, ", ")
	headers := strings.Join(cfg.AllowedHeaders, ", ")
	expose := strings.Join(cfg.ExposeHeaders, ", ")
	maxAge := strconv.Itoa(cfg.MaxAge)

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		allowedOrigin := originAllowed(origin, allowed)

		// Preflight: answer without touching business handlers.
		if c.Request.Method == http.MethodOptions {
			if allowedOrigin == "" {
				// Disallowed origin: still 204 so the browser sees a response,
				// but with no CORS headers it will refuse the real request.
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
			c.Header("Access-Control-Allow-Origin", allowedOrigin)
			c.Header("Access-Control-Allow-Methods", methods)
			c.Header("Access-Control-Allow-Headers", headers)
			c.Header("Access-Control-Allow-Credentials", "true")
			if expose != "" {
				c.Header("Access-Control-Expose-Headers", expose)
			}
			if cfg.MaxAge > 0 {
				c.Header("Access-Control-Max-Age", maxAge)
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		// Real request: attach allow-origin when allowed, then proceed.
		if allowedOrigin != "" {
			c.Header("Access-Control-Allow-Origin", allowedOrigin)
			c.Header("Access-Control-Allow-Credentials", "true")
			if expose != "" {
				c.Header("Access-Control-Expose-Headers", expose)
			}
		}
		c.Next()
	}
}

// originAllowed returns the origin value to echo back, or "" when the origin is
// not allowed. A "*" allowlist echoes the request's own origin (combined with
// Allow-Credentials, "*" cannot be sent literally per the CORS spec).
func originAllowed(origin string, allowed map[string]struct{}) string {
	if origin == "" {
		return ""
	}
	if _, ok := allowed["*"]; ok {
		return origin
	}
	if _, ok := allowed[origin]; ok {
		return origin
	}
	return ""
}
