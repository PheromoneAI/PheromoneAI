// Command gateway is the entry point of the agentmesh gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"log/slog"
	"os"

	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/httpserver"
	"github.com/agentmesh/agentmesh/internal/store/pg"
)

func main() {
	res := bootstrap.Run(config.ComponentGateway, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// gateway verifies JWTs/Service Tokens (shared secret) and encrypts. Signer
	// is built here so a bad JWT_SECRET fails fast at startup (exit 2).
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, true)

	// External-auth Authenticator (Bearer/HMAC) for /api/v1/* routes. Built here
	// so the shared cipher is exercised at startup; the AuthMiddleware is mounted
	// onto the v1 routes by add-agent-external-api. Close flushes pending
	// last_used_at updates on graceful shutdown.
	credStore := pg.NewCredentialStore(stores.PG.Pool, cryptoDeps.Cipher)
	authenticator := credentials.NewAuthenticator(credStore, stores.Redis.Client, cryptoDeps.Cipher)
	defer authenticator.Close()
	_ = authenticator // mounted by add-agent-external-api

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	// Business routes (MountFunc) are injected by later proposals
	// (add-agent-external-api, add-a2a-protocol, ...). nil = common probes only.
	srv := httpserver.New(httpserver.Gateway, res.Cfg.HTTP.Gateway, res.Cfg.App.Env, deps, nil)

	if err := srv.Run(ctx); err != nil {
		slog.Error("gateway http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("gateway shut down")
}
