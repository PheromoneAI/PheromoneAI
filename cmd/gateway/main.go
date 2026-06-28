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
	"github.com/agentmesh/agentmesh/internal/httpserver"
)

func main() {
	res := bootstrap.Run(config.ComponentGateway, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// gateway verifies JWTs/Service Tokens (shared secret) and encrypts. Signer
	// is built here so a bad JWT_SECRET fails fast at startup (exit 2).
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, true)

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	_ = cryptoDeps // wiring into Authenticator arrives with add-agent-external-api
	// Business routes (MountFunc) are injected by later proposals
	// (add-agent-external-api, add-a2a-protocol, ...). nil = common probes only.
	srv := httpserver.New(httpserver.Gateway, res.Cfg.HTTP.Gateway, res.Cfg.App.Env, deps, nil)

	if err := srv.Run(ctx); err != nil {
		slog.Error("gateway http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("gateway shut down")
}
