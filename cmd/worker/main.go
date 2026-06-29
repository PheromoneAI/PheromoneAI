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
	"github.com/agentmesh/agentmesh/internal/model"
	"github.com/agentmesh/agentmesh/internal/model/providers"
	"github.com/agentmesh/agentmesh/internal/plugin"
	pluginbuiltin "github.com/agentmesh/agentmesh/internal/plugin/builtin"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	"github.com/agentmesh/agentmesh/internal/streambridge"
	"github.com/agentmesh/agentmesh/internal/worker"
)

func main() {
	res := bootstrap.Run(config.ComponentWorker, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// worker encrypts/decrypts agent SK and model keys (no JWT signing — it is
	// not in the JWT domain). wantSigner=false.
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, false)

	// Register the built-in LLM providers and build the model loader. The
	// eino runner (add-worker-with-eino) calls LoadModel to resolve each run's
	// model; registering here makes the factories available before any run is
	// picked up. The loader decrypts API keys with the shared crypto Cipher.
	providers.RegisterAllBuiltinProviders()
	modelStore := pg.NewTeamModelStore(stores.PG.Pool)
	keyManager := model.NewKeyManager(cryptoDeps.Cipher)
	modelLoader := model.NewLoader(modelStore, keyManager)
	_ = modelLoader // wired into the eino runner by add-worker-with-eino

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	// Plugin subdomain: the worker loads Agent capabilities (tool groups +
	// skills + MCP servers) via the loader, and subscribes to the Redis
	// invalidation channel so an admin write drops the matching cache entry
	// across all worker replicas. Groups must be registered before the loader
	// can resolve an agent's tool_groups subset.
	pluginbuiltin.RegisterAllBuiltinGroups()
	objStore := bootstrap.OpenObjectStore(ctx, res.Cfg)
	pluginStore := pg.NewPluginStore(stores.PG.Pool)
	pluginLoader := plugin.NewLoader(pluginStore, objStore, cryptoDeps.Cipher)
	_ = pluginLoader // wired into the eino runner by add-worker-with-eino; exercised by tests now
	sub := plugin.NewInvalidationSubscriber(pluginLoader, stores.Redis, slog.Default())
	go func() {
		if err := sub.Run(ctx); err != nil {
			slog.Error("plugin invalidation subscriber exited", "error", err)
		}
	}()

	// StreamBridge Publisher: the Worker emits run events (tokens/thinking/tool)
	// through it; the eino runner (add-worker-with-eino) calls Publish during a
	// run. Built here so a bad stream_bridge config fails fast at startup.
	publisher, err := streambridge.NewPublisher(stores.Redis, publisherOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge publisher", "error", err)
		os.Exit(1)
	}
	defer func() { _ = publisher.Close() }()
	_ = publisher // wired into the eino runner by add-worker-with-eino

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
