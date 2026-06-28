// Command worker is the entry point of the agentmesh worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health, /ready, /metrics on a lightweight mux) and consumes the runs
// table via Advisory Lock.
package main

import (
	"log/slog"
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/health"
	"github.com/agentmesh/agentmesh/internal/worker"
)

func main() {
	res := bootstrap.Run(config.ComponentWorker, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// worker encrypts/decrypts agent SK and model keys (no JWT signing — it is
	// not in the JWT domain). wantSigner=false.
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, false)

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	_ = cryptoDeps // wiring into the eino runner arrives with add-worker-with-eino

	// Worker has no business HTTP; only the probe mux on :8090. The eino pool
	// (add-worker-with-eino) runs alongside this in a later proposal.
	deps := health.Deps{PG: stores.PG, Redis: stores.Redis}
	probe := worker.New(res.Cfg.Worker.ProbeAddr, deps)

	if err := probe.Run(ctx); err != nil {
		slog.Error("worker probe server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("worker shut down")
}
