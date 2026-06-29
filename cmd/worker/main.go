// Command worker is the entry point of the agentmesh worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health, /ready, /metrics on a lightweight mux) and consumes the runs
// table via Advisory Lock. A pool of goroutines (semaphore-bounded) each build
// an eino agent for a claimed run, stream events through the streambridge
// Publisher, and persist the terminal state + run_events audit. A heartbeat
// goroutine keeps live runs from looking stale to the reaper cronjob.
package main

import (
	"log/slog"
	"os"
	"time"

	"github.com/agentmesh/agentmesh/internal/agent/callback"
	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/internal/health"
	"github.com/agentmesh/agentmesh/internal/memory"
	"github.com/agentmesh/agentmesh/internal/model"
	"github.com/agentmesh/agentmesh/internal/model/providers"
	"github.com/agentmesh/agentmesh/internal/plugin"
	pluginbuiltin "github.com/agentmesh/agentmesh/internal/plugin/builtin"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	"github.com/agentmesh/agentmesh/internal/streambridge"
	"github.com/agentmesh/agentmesh/internal/worker"
	"github.com/agentmesh/agentmesh/internal/worker/checkpoint"
)

func main() {
	res := bootstrap.Run(config.ComponentWorker, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// worker encrypts/decrypts agent SK and model keys (no JWT signing — it is
	// not in the JWT domain). wantSigner=false.
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, false)

	// Register the built-in LLM providers. The legacy registry backs the admin
	// provider-name validation; the eino registry backs the worker's
	// LoadEinoModel (real eino ChatModels for adk). The loader decrypts API keys
	// with the shared crypto Cipher.
	providers.RegisterAllBuiltinProviders()
	providers.RegisterAllBuiltinEinoProviders()
	modelStore := pg.NewTeamModelStore(stores.PG.Pool)
	keyManager := model.NewKeyManager(cryptoDeps.Cipher)
	modelLoader := model.NewLoader(modelStore, keyManager)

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
	sub := plugin.NewInvalidationSubscriber(pluginLoader, stores.Redis, slog.Default())
	go func() {
		if err := sub.Run(ctx); err != nil {
			slog.Error("plugin invalidation subscriber exited", "error", err)
		}
	}()

	// StreamBridge: the Worker emits run events (tokens/thinking/tool) through
	// the Publisher and watches the cancel channel through the Subscriber. Built
	// here so a bad stream_bridge config fails fast at startup. The Subscriber's
	// PG-status fallback is nil (the worker is the status writer, not a reader).
	publisher, err := streambridge.NewPublisher(stores.Redis, publisherOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge publisher", "error", err)
		os.Exit(1)
	}
	defer func() { _ = publisher.Close() }()

	subscriber, err := streambridge.NewSubscriber(stores.Redis, subscriberOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge subscriber", "error", err)
		os.Exit(1)
	}
	defer func() { _ = subscriber.Close() }()

	// Probe server: /health /ready /metrics on :8090. Business metrics register
	// on its private registry before Run so /metrics serves them from the start.
	deps := health.Deps{PG: stores.PG, Redis: stores.Redis}
	probe := worker.New(res.Cfg.Worker.ProbeAddr, deps)
	metrics := worker.NewMetrics(probe.Registry())

	// Execution engine: PG CheckPointStore (adk resume), the worker store
	// (FetchAndLock/UpdateRunStatus/heartbeat/run_events), and the runner that
	// builds an eino agent per run. The agent store is the existing pg.AgentStore
	// (GetAgentByID satisfies worker.AgentStore).
	cpStore := checkpoint.NewPGStore(stores.PG.Pool)
	workerStore := pg.NewWorkerStore(stores.PG.Pool)
	agentStore := pg.NewAgentStore(stores.PG.Pool)
	// CancelRegistry maps run_id → cancel fn so the heartbeat fallback channel
	// can cancel a run by run_id. Shared between the runner (Register/Unregister
	// per run) and the heartbeat (Cancel on each interrupted run it scans).
	registry := worker.NewCancelRegistry()
	runner := worker.NewRunner(
		agentStore, modelLoader, pluginLoader,
		publisher, subscriber, cpStore, workerStore,
		metrics, worker.DefaultRunnerConfig(),
	)
	runner.SetRegistry(registry)

	// Async-MCP-callback: the Worker signs ref_tokens (with the shared JWT
	// secret, even though the worker is not in the JWT domain — ref_token is a
	// separate token type) and hands callback-enabled MCP tools a callback URL
	// built from worker.callback_base_url. Today buildTools only exposes builtin
	// ToolGroup tools (the eino MCP client lands with a later proposal), so the
	// signer/base URL are dormant; an empty base URL is WARN, not fatal — the
	// run fails only if it actually hits a callback_enabled tool (spec scenario).
	if res.Cfg.JWT.Secret != "" {
		runner.SetCallbackConfig(
			callback.NewRefTokenSigner(crypto.SignerConfig{
				Secret:   []byte(res.Cfg.JWT.Secret),
				Issuer:   res.Cfg.JWT.Issuer,
				Audience: res.Cfg.JWT.Audience,
			}),
			res.Cfg.Worker.CallbackBaseURL,
		)
	}
	if res.Cfg.Worker.CallbackBaseURL == "" {
		slog.Warn("worker.callback_base_url is empty; async-MCP-callback injection will fail if a callback_enabled tool is invoked")
	}

	// Memory system (add-memory-system): the worker is the sole consumer. Build
	// the embedder (Redis-cached), the Redis debounce queue, the retriever +
	// middleware wired into the runner, and the background ExtractorLoop. All
	// nil when memory.enabled=false (the runner's hooks no-op). The extraction
	// LLM is loaded from cfg.Memory.ExtractionModel (a team_models.id); an empty
	// value disables extraction (the queue still enqueues but nothing drains —
	// configure extraction_model to enable the full loop).
	var memMetrics *memory.Metrics
	if res.Cfg.Memory.Enabled {
		memMetrics = memory.NewMetrics(probe.Registry())
		embedder, err := memory.NewEmbedder(memory.EmbeddingConfig{
			Provider:   res.Cfg.Memory.Retrieval.EmbeddingProvider,
			APIKey:     res.Cfg.Memory.Retrieval.EmbeddingAPIKey,
			BaseURL:    res.Cfg.Memory.Retrieval.EmbeddingBaseURL,
			Model:      res.Cfg.Memory.Retrieval.EmbeddingModel,
			Dimensions: res.Cfg.Memory.Retrieval.EmbeddingDimensions,
		})
		if err != nil {
			slog.Warn("memory embedder disabled", "error", err)
		} else {
			embedder = memory.WithCache(embedder, stores.Redis.Client)
		}
		memQueue := memory.NewRedisQueue(stores.Redis.Client)
		memStore := pg.NewMemoryStore(stores.PG.Pool)
		retriever := memory.NewRetriever(memStore, embedder, memory.RetrieverConfig{
			TopK:        res.Cfg.Memory.Retrieval.TopK,
			SearchLimit: 30,
			RRFK:        res.Cfg.Memory.Retrieval.RRFK,
		})
		mw := memory.NewMiddleware(memQueue, stores.Redis.Client, memory.MiddlewareConfig{
			ContextTTLSeconds: res.Cfg.Memory.ContextTTL,
			DebounceSeconds:   res.Cfg.Memory.DebounceSeconds,
		}, slog.Default())
		runner.SetMemoryDeps(retriever, mw)

		if res.Cfg.Memory.ExtractionModel != "" {
			extLLM, _, lerr := modelLoader.LoadEinoModel(ctx, res.Cfg.Memory.ExtractionModel)
			if lerr != nil {
				slog.Warn("memory extraction disabled: cannot load extraction_model", "model", res.Cfg.Memory.ExtractionModel, "error", lerr)
			} else {
				extractor := memory.NewExtractor(
					memQueue, memStore, embedder, memory.NewEinoExtractorLLM(extLLM), stores.Redis.Client,
					memory.DefaultExtractorConfig(), memMetrics, slog.Default(),
				)
				go func() {
					if err := extractor.RunLoop(ctx); err != nil {
						slog.Error("memory extractor loop exited", "error", err)
					}
				}()
			}
		} else {
			slog.Warn("memory extraction disabled: memory.extraction_model is empty (enqueue works, extraction does not drain)")
		}
	}

	workerID := worker.WorkerID()
	pool := worker.NewPool(worker.PoolConfig{
		Concurrency:     res.Cfg.Worker.Concurrency,
		FetchIdleSleep:  time.Duration(res.Cfg.Worker.FetchIdleSleepMs) * time.Millisecond,
		ShutdownTimeout: time.Duration(res.Cfg.Worker.ShutdownTimeoutSeconds) * time.Second,
	}, workerID, workerStore, runner)

	heartbeat := worker.NewHeartbeat(worker.HeartbeatConfig{
		Interval: time.Duration(res.Cfg.Worker.HeartbeatIntervalSeconds) * time.Second,
	}, workerID, workerStore).WithCancelFallback(workerStore, registry, metrics)

	// Run probe + heartbeat + pool. The probe runs on the main goroutine; the
	// heartbeat and pool run alongside. On SIGTERM (ctx cancel) the pool drains
	// in-flight runs (bounded by ShutdownTimeout), then we close the
	// streambridge + DB/Redis (via deferred Shutdown) and exit 0.
	go func() {
		if err := heartbeat.Run(ctx); err != nil {
			slog.Error("heartbeat exited", "error", err)
		}
	}()
	go func() {
		if err := pool.Run(ctx); err != nil {
			slog.Error("pool exited", "error", err)
			stop() // a fatal pool error tears the worker down so K8s restarts it
		}
	}()

	if err := probe.Run(ctx); err != nil {
		slog.Error("worker probe server exited with error", "error", err)
		os.Exit(1)
	}
	// ctx cancelled (SIGTERM): probe.Run returned after shutdown. The pool's
	// Run has also returned (ctx done) and drained. Defer chain closes
	// publisher/subscriber/DB/Redis.
	slog.Info("worker shut down")
}

// subscriberOptions maps the config.StreamBridgeConfig to SubscriberOptions. The
// worker's subscriber only needs cancel-channel + event subscribe; the PG-status
// fallback is disabled (nil) since the worker writes status, it does not poll
// it. Reconnect tuning is shared with the publisher.
func subscriberOptions(cfg *config.Config) streambridge.SubscriberOptions {
	sb := cfg.StreamBridge
	return streambridge.SubscriberOptions{
		Backend:   backendOrDefault(sb.Backend),
		Reconnect: reconnectOptions(sb),
	}
}
