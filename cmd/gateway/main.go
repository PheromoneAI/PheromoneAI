// Command gateway is the entry point of the agentmesh gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"log/slog"
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	res := bootstrap.Run(config.ComponentGateway, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	// HTTP server wiring lands in bootstrap-http-server. Until then the process
	// holds its PG/Redis connections and waits for a termination signal.
	<-ctx.Done()
	slog.Info("gateway shutting down")
}
