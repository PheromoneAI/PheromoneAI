// Package handler holds the shared HTTP handlers mounted on every pheromoneai
// HTTP server (admin, gateway). The worker does not use gin and reuses the
// underlying internal/health check directly via its own mux.
package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/health"
)

// Liveness is the /health handler: always 200. It never touches dependencies so
// a transient DB/Redis outage stops traffic (via /ready) without restarting the
// pod (restart cannot fix a dependency).
func Liveness(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Readiness is the /ready handler. It pings PG and Redis (via health.Check) and
// returns 200 when both are reachable, 503 otherwise. deps is captured at server
// assembly time.
func Readiness(deps health.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		res, ok := health.Check(c.Request.Context(), deps)
		if ok {
			c.JSON(http.StatusOK, res)
			return
		}
		c.JSON(http.StatusServiceUnavailable, res)
	}
}
