// Command worker is the entry point of the agentmesh worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health and /metrics) and consumes the runs table via Advisory Lock.
package main

import (
	"log/slog"
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
)

func main() {
	res := bootstrap.Run(config.ComponentWorker, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	// Worker pool + eino runner land in add-worker-with-eino. Until then the
	// process holds its PG/Redis connections and waits for a termination signal.
	<-ctx.Done()
	slog.Info("worker shutting down")
}
