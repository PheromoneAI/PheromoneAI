// Command gateway is the entry point of the agentmesh gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"log/slog"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	"github.com/agentmesh/agentmesh/internal/agent/externalapi/handler"
	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/httpserver"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	"github.com/agentmesh/agentmesh/internal/streambridge"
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
	// onto the v1 routes by the externalAPIHandler below. Close flushes pending
	// last_used_at updates on graceful shutdown.
	credStore := pg.NewCredentialStore(stores.PG.Pool, cryptoDeps.Cipher)
	authenticator := credentials.NewAuthenticator(credStore, stores.Redis.Client, cryptoDeps.Cipher)
	defer authenticator.Close()

	// External run API (/api/v1/agents/:id/runs/*). The Authenticator middleware
	// guards the routes; the handler writes pending run rows and serves the v0.1
	// stream/wait/get placeholders (Phase 6 swaps in real SSE + Worker).
	runStore := pg.NewRunStore(stores.PG.Pool)
	externalAPIHandler := handler.NewHandler(runStore, run.NewCreator(runStore), handler.HandlerConfig{})

	// StreamBridge Subscriber: the gateway drains a run's events from Redis and
	// (in add-gateway-sse-and-sandbox) forwards them over SSE. Built here so a
	// bad stream_bridge config fails fast at startup.
	subscriber, err := streambridge.NewSubscriber(stores.Redis, subscriberOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge subscriber", "error", err)
		os.Exit(1)
	}
	defer func() { _ = subscriber.Close() }()
	_ = subscriber // wired into the SSE handler by add-gateway-sse-and-sandbox

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	mount := func(_ *httpserver.Server, g *gin.RouterGroup) {
		externalAPIHandler.Register(g, authenticator.AuthMiddleware())
	}
	srv := httpserver.New(httpserver.Gateway, res.Cfg.HTTP.Gateway, res.Cfg.App.Env, deps, mount)

	if err := srv.Run(ctx); err != nil {
		slog.Error("gateway http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("gateway shut down")
}
