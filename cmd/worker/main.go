// Command worker is the entry point of the pheromoneai worker binary.
//
// worker runs the eino execution engine. It has no business HTTP entry point
// (only /health, /ready, /metrics on a lightweight mux) and consumes the runs
// table via Advisory Lock. A pool of goroutines (semaphore-bounded) each build
// an eino agent for a claimed run, stream events through the streambridge
// Publisher, and persist the terminal state + run_events audit. A heartbeat
// goroutine keeps live runs from looking stale to the reaper cronjob.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/bootstrap"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/health"
	"github.com/PheromoneAI/pheromoneai/internal/memory"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/model/providers"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	pluginbuiltin "github.com/PheromoneAI/pheromoneai/internal/plugin/builtin"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	"github.com/PheromoneAI/pheromoneai/internal/worker"
	"github.com/PheromoneAI/pheromoneai/internal/worker/checkpoint"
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

	// A2A protocol: the Worker injects a2a_call + discover_agents into every
	// Agent's tool list. The GatewayClient calls the gateway's /a2a/* endpoints
	// (with the per-run Service Token) + SUBSCRIBEs to Redis run:{task_id}:status
	// for the synchronous wait. The Service Token signer shares the JWT_SECRET.
	// The async callback injects an a2a_result external_event back into the
	// caller's thread (runStore implements a2a.A2ARunStore + run.CallbackStore).
	a2aMetrics := a2a.NewMetrics(probe.Registry())
	if res.Cfg.JWT.Secret != "" && res.Cfg.Worker.CallbackBaseURL != "" {
		a2aSigner, err := a2a.NewServiceTokenSigner(crypto.SignerConfig{
			Secret:   []byte(res.Cfg.JWT.Secret),
			Issuer:   res.Cfg.JWT.Issuer,
			Audience: res.Cfg.JWT.Audience,
		})
		if err != nil {
			slog.Error("open a2a service token signer", "error", err)
			os.Exit(1)
		}
		gatewayClient := a2a.NewGatewayClient(a2a.GatewayClientConfig{
			BaseURL: res.Cfg.Worker.CallbackBaseURL,
			Redis:   stores.Redis.Client,
		})
		runner.SetA2AConfig(agentStore, gatewayClient, a2aSigner, a2aMetrics)
		// The async-callback path uses the RunStore (pg.RunStore implements
		// a2a.A2ARunStore + run.CallbackStore + run.Store). The inject-run
		// Creator needs the CallbackStore wired so CreateInjectRun can write the
		// a2a_result inject run back into the caller's thread.
		a2aRunStore := pg.NewRunStore(stores.PG.Pool)
		runner.SetA2ACallback(a2aRunStore, a2aRunStore, run.NewCreator(a2aRunStore, run.WithCallbackStore(a2aRunStore)))
	} else {
		slog.Warn("a2a tools disabled (JWT secret or callback_base_url empty); a2a_call/discover_agents will not be injected")
	}

	// Eval subsystem (add-eval-system): construct the eval Engine with the
	// Runner as its StepExecutor (the Runner implements eval.StepExecutor via
	// ExecuteStep — it reuses the eino agent build + drain but writes no
	// runs/run_events), a Redis Pub/Sub ProgressPublisher for the eval progress
	// channel, a v0.1 noop Judge (real LLM-judge wiring lands with a later
	// change once the judge model selection is decided), and the eval Store +
	// Metrics. Then inject the Engine back into the Runner via SetEvalEngine —
	// the Runner↔Engine cycle is broken by this setter. A runs row carrying
	// metadata_json.eval_run_id dispatches to the Engine instead of the default
	// eino runner.
	evalStore := pg.NewEvalStore(stores.PG.Pool)
	evalMetrics := eval.NewMetrics(probe.Registry())
	evalPub := worker.NewRedisProgressPublisher(stores.Redis, slog.Default())
	judgeClient := worker.NewNoopJudgeClient() // TODO(eval-judge): wire a real eino-backed JudgeClient (config.Eval.JudgeModelID).
	evalEngine := eval.NewEngine(
		evalStore, runner, evalPub, eval.NewJudge(judgeClient),
		evalMetrics, slog.Default(),
		eval.WithMockMCPServers(toEvalMockMCPServers(res.Cfg.Eval.MockMCPServers)),
		eval.WithParallelTestCases(res.Cfg.Eval.ParallelTestCasesDefault),
	)
	runner.SetEvalEngine(evalEngine)

	// Memory system (add-memory-system): the worker is the sole consumer. The
	// embedder/queue/metrics/retriever/middleware/extractor are built inside
	// wireMemory; all no-op when memory.enabled=false.
	wireMemory(ctx, res.Cfg, stores, probe.Registry(), modelLoader, runner)

	// Token-quota reconciler (add-rate-limit-quota). Corrects the gateway's
	// pre-allocation against real run usage after each run. The RedisCounter
	// shares the gateway's Redis keyspace (quota:{agent}:tokens:{window}); the
	// metrics register on the worker probe registry. Best-effort: Redis errors
	// are logged + metric'd inside Reconcile and never block the run.
	quotaCounter := ratelimit.NewRedisCounter(stores.Redis.Client)
	quotaMetrics := ratelimit.NewPromMetrics(probe.Registry())
	runner.SetReconciler(ratelimit.NewReconciler(quotaCounter, quotaMetrics, slog.Default()))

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
// wireMemory builds the cross-session memory subsystem (embedder + Redis
// debounce queue + retriever + middleware + background ExtractorLoop) and wires
// it into the runner. It is a no-op when memory.enabled=false. The extraction
// LLM is loaded from cfg.Memory.ExtractionModel (a team_models.id); an empty
// value disables extraction (the queue still enqueues but nothing drains). All
// memory deps are nil-safe on the runner, so a partial wiring failure WARNs and
// leaves the runner running without that piece.
func wireMemory(
	ctx context.Context,
	cfg *config.Config,
	stores *bootstrap.Stores,
	registry *prometheus.Registry,
	modelLoader *model.Loader,
	runner *worker.Runner,
) {
	if !cfg.Memory.Enabled {
		return
	}
	memMetrics := memory.NewMetrics(registry)
	embedder, err := memory.NewEmbedder(memory.EmbeddingConfig{
		Provider:   cfg.Memory.Retrieval.EmbeddingProvider,
		APIKey:     cfg.Memory.Retrieval.EmbeddingAPIKey,
		BaseURL:    cfg.Memory.Retrieval.EmbeddingBaseURL,
		Model:      cfg.Memory.Retrieval.EmbeddingModel,
		Dimensions: cfg.Memory.Retrieval.EmbeddingDimensions,
	})
	if err != nil {
		slog.Warn("memory embedder disabled", "error", err)
	} else {
		embedder = memory.WithCache(embedder, stores.Redis.Client)
	}
	memQueue := memory.NewRedisQueue(stores.Redis.Client)
	memStore := pg.NewMemoryStore(stores.PG.Pool)
	retriever := memory.NewRetriever(memStore, embedder, memory.RetrieverConfig{
		TopK:        cfg.Memory.Retrieval.TopK,
		SearchLimit: 30,
		RRFK:        cfg.Memory.Retrieval.RRFK,
	})
	mw := memory.NewMiddleware(memQueue, stores.Redis.Client, memory.MiddlewareConfig{
		ContextTTLSeconds: cfg.Memory.ContextTTL,
		DebounceSeconds:   cfg.Memory.DebounceSeconds,
	}, slog.Default())
	runner.SetMemoryDeps(retriever, mw)

	if cfg.Memory.ExtractionModel == "" {
		slog.Warn("memory extraction disabled: memory.extraction_model is empty (enqueue works, extraction does not drain)")
		return
	}
	extLLM, _, lerr := modelLoader.LoadEinoModel(ctx, cfg.Memory.ExtractionModel)
	if lerr != nil {
		slog.Warn("memory extraction disabled: cannot load extraction_model", "model", cfg.Memory.ExtractionModel, "error", lerr)
		return
	}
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

func subscriberOptions(cfg *config.Config) streambridge.SubscriberOptions {
	sb := cfg.StreamBridge
	return streambridge.SubscriberOptions{
		Backend:   backendOrDefault(sb.Backend),
		Reconnect: reconnectOptions(sb),
	}
}

// toEvalMockMCPServers maps the config-layer mock MCP server list to the
// eval-package type the Engine consumes. config.EvalMockMCPServer and
// eval.MockMCPServer are structurally identical; this copy keeps the config
// package free of an eval import.
func toEvalMockMCPServers(in []config.EvalMockMCPServer) []eval.MockMCPServer {
	if len(in) == 0 {
		return nil
	}
	out := make([]eval.MockMCPServer, len(in))
	for i, s := range in {
		out[i] = eval.MockMCPServer{URL: s.URL, Headers: s.Headers}
	}
	return out
}
