// Command gateway is the entry point of the pheromoneai gateway binary.
//
// gateway is the external entry point (Bearer/HMAC domain): /api/v1/* runs,
// /a2a/* protocol, /share/* public reports, and /api/v1/callbacks/mcp/* async
// callbacks. It is the low-frequency, stable release track for external clients.
package main

import (
	"log/slog"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	a2ahandler "github.com/PheromoneAI/pheromoneai/internal/a2a/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/agent/externalapi/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/bootstrap"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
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

	// StreamBridge Subscriber: the gateway drains each run's events from Redis
	// and forwards them over SSE. Built here so a bad stream_bridge config fails
	// fast at startup; Close is a no-op for the Redis subscriber (each Subscribe
	// owns its goroutine + PubSub).
	subscriber, err := streambridge.NewSubscriber(stores.Redis, subscriberOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge subscriber", "error", err)
		os.Exit(1)
	}
	defer func() { _ = subscriber.Close() }()

	// StreamBridge Publisher: the gateway uses it solely for PublishCancel —
	// XADDing the cancel signal to run:{rid}:cancel so the Worker's watchCancel
	// (XREAD) picks it up. The event stream itself is published by the Worker.
	publisher, err := streambridge.NewPublisher(stores.Redis, publisherOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge publisher", "error", err)
		os.Exit(1)
	}
	defer func() { _ = publisher.Close() }()

	// External run API (/api/v1/agents/:id/runs/*). The Authenticator middleware
	// guards the routes; the handler writes pending run rows and forwards the
	// Worker's execution events over SSE (stream) or returns on the end event
	// (wait). The Subscriber drains the Redis Stream the Worker publishes to;
	// the Publisher carries the cancel signal. CancelStore is the RunStore
	// (it implements both run.Store and run.CancelStore).
	runStore := pg.NewRunStore(stores.PG.Pool)
	// refTokenSigner verifies async-MCP-callback ref_tokens. The callback route
	// is NOT behind the Authenticator (external MCP servers hold no AK/SK); the
	// ref_token is the sole credential. Built from the same JWT secret/iss/aud
	// the access-token Signer uses (single JWT_SECRET shared by admin/gateway/
	// worker), so a token the Worker signs verifies here.
	refTokenSigner := callback.NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte(res.Cfg.JWT.Secret),
		Issuer:   res.Cfg.JWT.Issuer,
		Audience: res.Cfg.JWT.Audience,
	})
	externalAPIHandler := handler.NewHandler(runStore, run.NewCreator(runStore, run.WithCallbackStore(runStore)), handler.HandlerConfig{
		Subscriber:          subscriber,
		CancelStore:         runStore,
		Publisher:           publisher,
		CallbackStore:       runStore,
		RefTokenSigner:      refTokenSigner,
		CallbackWaitTimeout: 60 * time.Second,
		WaitTimeout:         time.Duration(res.Cfg.Gateway.SSE.WaitTimeoutSeconds) * time.Second,
		HeartbeatGap:        time.Duration(res.Cfg.Gateway.SSE.HeartbeatIntervalSeconds) * time.Second,
	})

	// Rate-limit / quota (add-rate-limit-quota). The QuotaCache wraps the
	// agent_quotas store with a 30s TTL LRU so the middleware does not hit PG per
	// request. The RedisCounter is the 4-dimension counter over the shared Redis
	// pool. quotaMetrics is registered on the server's registry inside the mount
	// closure (the registry is constructed with the server). When rate-limit is
	// disabled in config, quotaMW is nil and the routes run passthrough.
	quotaStore := pg.NewQuotaStore(stores.PG.Pool)
	quotaCache := ratelimit.NewQuotaCache(quotaStore)
	quotaCounter := ratelimit.NewRedisCounter(stores.Redis.Client)
	quotaMetrics := ratelimit.NewPromMetrics(nil)
	var quotaMW gin.HandlerFunc
	var callbackIPMW gin.HandlerFunc
	if res.Cfg.Gateway.RateLimit.Enabled {
		quotaMW = ratelimit.QuotaMiddleware(ratelimit.MiddlewareDeps{
			Store:   quotaCache,
			Counter: quotaCounter,
			Config: ratelimit.Config{
				DefaultInputTokenEstimate: res.Cfg.Gateway.RateLimit.DefaultInputTokenEstimate,
				MinEstimate:               res.Cfg.Gateway.RateLimit.MinEstimate,
				MaxEstimate:               res.Cfg.Gateway.RateLimit.MaxEstimate,
			},
			Metrics: quotaMetrics,
		})
		callbackIPMW = ratelimit.CallbackIPMiddleware(quotaCounter, res.Cfg.Gateway.RateLimit.CallbackIPRPMLimit, nil, quotaMetrics)
	}

	// A2A protocol endpoints (/a2a/* + /.well-known/agent-card.json). The agent
	// store backs the Agent Card read/write + discover catalog; the run store
	// backs a2a task create/get + the async-callback caller lookup; the publisher
	// carries the cancel signal. The A2AAuth middleware accepts a Service Token
	// (X-Service-Token, internal agent-to-agent), an external Bearer/HMAC
	// credential, or a user JWT (direct user call).
	agentStore := pg.NewAgentStore(stores.PG.Pool)
	rbacStore := pg.NewRBACStore(stores.PG.Pool)
	userStore := pg.NewUserStore(stores.PG.Pool)
	serviceTokenSigner, err := a2a.NewServiceTokenSigner(crypto.SignerConfig{
		Secret:   []byte(res.Cfg.JWT.Secret),
		Issuer:   res.Cfg.JWT.Issuer,
		Audience: res.Cfg.JWT.Audience,
	})
	if err != nil {
		slog.Error("open a2a service token signer", "error", err)
		os.Exit(1)
	}
	a2aHandler := a2ahandler.NewHandler(a2ahandler.HandlerConfig{
		CardStore:     agentStore,
		DiscoverStore: agentStore,
		RunStore:      runStore,
		CancelStore:   runStore,
		Publisher:     publisher,
		RBACStore:     rbacStore,
		Creator:       run.NewCreator(runStore),
		Metrics:       a2a.NoopMetrics(), // wired on the server's registry in mount
		GatewayBase:   res.Cfg.Gateway.BaseURL,
	})
	a2aAuth := a2ahandler.A2AAuth(a2ahandler.AuthDeps{
		ServiceToken: serviceTokenSigner,
		JWT:          middleware.NewJWT(cryptoDeps.Signer, userStore),
		External:     authenticator,
	})

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	mount := func(srv *httpserver.Server, g *gin.RouterGroup) {
		// Register the cancel + callback metrics on the server's registry (the
		// registry is owned by the server, constructed after the handler).
		externalAPIHandler.SetCancelRegistry(srv.Registry())
		externalAPIHandler.SetCallbackRegistry(srv.Registry())
		quotaMetrics.Register(srv.Registry())
		externalAPIHandler.Register(g, authenticator.AuthMiddleware(), quotaMW)
		// The callback route is NOT behind the Authenticator (external MCP
		// servers hold no AK/SK); ref_token verification is the sole credential.
		externalAPIHandler.RegisterCallback(g, callbackIPMW)
		// A2A: wire the metrics on the server's registry, then mount the routes.
		a2aHandler.SetMetrics(srv.Registry())
		a2aHandler.Register(g, a2aAuth)
	}
	srv := httpserver.New(httpserver.Gateway, res.Cfg.HTTP.Gateway, res.Cfg.App.Env, deps, mount)

	if err := srv.Run(ctx); err != nil {
		slog.Error("gateway http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("gateway shut down")
}
