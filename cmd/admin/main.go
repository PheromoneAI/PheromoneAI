// Command admin is the entry point of the pheromoneai admin binary.
//
// admin serves the B-side backoffice API (JWT domain): Team / Agent / Skill /
// MCP / credential management / evaluation / sandbox / platform administration.
// It is the high-frequency release track that follows the Web frontend.
package main

import (
	"log/slog"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	adminhandler "github.com/PheromoneAI/pheromoneai/internal/admin/handler"
	credhandler "github.com/PheromoneAI/pheromoneai/internal/agent/credentials/handler"
	extapi "github.com/PheromoneAI/pheromoneai/internal/agent/externalapi/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/bootstrap"
	"github.com/PheromoneAI/pheromoneai/internal/config"
	evalhandler "github.com/PheromoneAI/pheromoneai/internal/eval/handler"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/memory"
	memoryhandler "github.com/PheromoneAI/pheromoneai/internal/memory/handler"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	modelhandler "github.com/PheromoneAI/pheromoneai/internal/model/handler"
	"github.com/PheromoneAI/pheromoneai/internal/model/providers"
	pluginbuiltin "github.com/PheromoneAI/pheromoneai/internal/plugin/builtin"
	pluginhandler "github.com/PheromoneAI/pheromoneai/internal/plugin/handler"
	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	rlhandler "github.com/PheromoneAI/pheromoneai/internal/ratelimit/handler"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
	teamhandler "github.com/PheromoneAI/pheromoneai/internal/team/handler"
	"github.com/PheromoneAI/pheromoneai/internal/upload"
)

func main() {
	res := bootstrap.Run(config.ComponentAdmin, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	// admin signs JWTs (OIDC login) and encrypts business secrets (model API
	// keys, agent SK). Fail-fast exit(2) if the secrets are missing/malformed.
	cryptoDeps := bootstrap.OpenCrypto(res.Cfg, true)

	// Auth wiring: GitHub provider → binder → handler. admin is the sole OIDC
	// consumer (ARCHITECTURE §3).
	userStore := pg.NewUserStore(stores.PG.Pool)
	binder := auth.NewBinder(userStore, res.Cfg.Auth.BootstrapAdminSubject)
	provider := auth.NewGitHubProvider(auth.OIDCClientConfig{
		ClientID:     res.Cfg.Auth.OIDC.ClientID,
		ClientSecret: res.Cfg.Auth.OIDC.ClientSecret,
		RedirectURL:  res.Cfg.Auth.OIDC.RedirectURL,
		Scopes:       res.Cfg.Auth.OIDC.Scopes,
	})
	authHandler := auth.NewHandler(provider, binder, cryptoDeps.Signer, userStore, auth.HandlerConfig{
		StateCookieName:      res.Cfg.Auth.StateCookieName,
		StateTTL:             res.Cfg.Auth.StateTTL,
		PostLoginRedirectURL: res.Cfg.Auth.PostLoginRedirectURL,
		SecureCookie:         res.Cfg.App.Env == "production",
	})

	jwtMW := middleware.NewJWT(cryptoDeps.Signer, userStore)

	// RBAC: Team/Agent role enforcement for admin's JWT-protected routes. The
	// store backs the LRU-cached lookups; rbacMW is handed to business handlers
	// (add-team-management, add-agent-crud-lifecycle, ...) to guard their
	// routes with RequireTeamRole / RequireAgentRole / RequirePlatformAdmin.
	rbacStore := pg.NewRBACStore(stores.PG.Pool)
	rbacMW := rbac.New(rbacStore)

	// Team subdomain: CRUD, member management, onboarding, platform-admin
	// cross-team view. Routes mount on the JWT-protected group; sub-groups are
	// guarded by rbacMW (RequireTeamRole / RequirePlatformAdmin). The team store
	// shares the user store for target-user existence checks.
	teamStore := pg.NewTeamStore(stores.PG.Pool, userStore)
	// QuotaStore satisfies ratelimit.QuotaStore + HistoryStore + TeamUsageStore;
	// the RedisCounter backs the per-agent rpm_current field. Both are wired into
	// the team handler so GET /api/teams/:tid/usage can aggregate runs + quota
	// (PG) and live RPM (Redis) across every active agent in the team.
	teamQuotaStore := pg.NewQuotaStore(stores.PG.Pool)
	teamCounter := ratelimit.NewRedisCounter(stores.Redis.Client)
	teamHandler := teamhandler.NewHandler(teamStore, rbacMW, teamhandler.HandlerConfig{
		UsageStore: teamQuotaStore,
		Counter:    teamCounter,
	})

	// Model subdomain: team_models CRUD (API-key AES encryption + masked
	// preview) + the LLMProvider registry/loader. Providers are registered
	// explicitly (not via init) so build order stays visible; the loader caches
	// built providers for the (Phase 6) worker, and the handler invalidates the
	// cache on config changes. admin encrypts with the shared crypto Cipher.
	providers.RegisterAllBuiltinProviders()
	modelStore := pg.NewTeamModelStore(stores.PG.Pool)
	keyManager := model.NewKeyManager(cryptoDeps.Cipher)
	modelLoader := model.NewLoader(modelStore, keyManager)
	modelHandler := modelhandler.NewHandler(modelStore, rbacMW, keyManager, modelLoader, modelhandler.HandlerConfig{})

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	// Plugin subdomain: Skill/MCP registry CRUD + agent capability links.
	// Groups are registered explicitly (not via init) for build-order clarity;
	// the object store holds SKILL.md content (admin uploads, worker fetches).
	// admin's loader is nil — it does not call LoadCapabilities; it invalidates
	// worker caches via Redis Publish after each capability write.
	pluginbuiltin.RegisterAllBuiltinGroups()
	objStore := bootstrap.OpenObjectStore(ctx, res.Cfg)
	pluginStore := pg.NewPluginStore(stores.PG.Pool)
	pluginHandler := pluginhandler.NewHandler(pluginStore, rbacMW, rbacStore, objStore, cryptoDeps.Cipher, nil, stores.Redis, pluginhandler.HandlerConfig{})

	// Avatar upload subdomain (add-avatar-uploads): POST /api/uploads (JWT)
	// writes to an isolated uploads bucket; GET /api/uploads/:key is public so
	// login/share pages render avatars without a session. The handler depends
	// on the ObjectStore interface (not the concrete MinIOStore) so it stays
	// testable without a real S3.
	uploadHandler := upload.NewHandler(objStore, res.Cfg.ObjectStore.UploadsBucket, upload.HandlerConfig{})

	// Agent subdomain: CRUD + lifecycle + duplicate + import/export. The team
	// list shell (GET /api/teams/:tid/agents) is owned here and replaces the
	// add-team-management placeholder. Groups are validated against the plugin
	// registry; capability invalidation is published to the worker via Redis.
	// The real credentials.Hook is wired so first publish mints AK/SK + default
	// bearer inside the publish transaction.
	agentHandler := newAgentHandler(stores.PG.Pool, rbacMW, rbacStore, stores.Redis, cryptoDeps.Cipher, res.Cfg.Gateway.BaseURL)

	// Credential management subdomain: Bearer Token CRUD + AK/SK view/reveal/
	// reset + /api/auth/verification-token second factor. Routes mount on the
	// JWT group (admin JWT domain, never external Bearer/HMAC).
	credStore := pg.NewCredentialStore(stores.PG.Pool, cryptoDeps.Cipher)
	credHandler := credhandler.NewHandler(credStore, rbacMW, rbacStore, stores.Redis, cryptoDeps.Cipher, credhandler.HandlerConfig{})

	// Memory management API (add-memory-system): GET/DELETE/POST-extract on
	// /api/agents/:name/memories, mounted on the JWT group. The queue is built
	// only when memory is enabled (the extract endpoint returns 503 otherwise).
	memoryStore := pg.NewMemoryStore(stores.PG.Pool)
	var memQueue memory.Queue
	if res.Cfg.Memory.Enabled {
		memQueue = memory.NewRedisQueue(stores.Redis.Client)
	}
	memoryHandler := memoryhandler.NewHandler(memoryStore, memQueue, rbacStore, slog.Default())

	// Sandbox + join SSE endpoints (admin JWT domain). The sandbox lets a user
	// test a draft/disabled agent in the Web chat; join lets the Web reconnect
	// to an in-progress run. Both share the external-API run handler with a
	// StreamBridge Subscriber (admin drains the same Redis Stream the Worker
	// publishes to). rbacStore resolves agent :name (sandbox) and backs the
	// join RBAC check.
	subscriber, err := streambridge.NewSubscriber(stores.Redis, subscriberOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge subscriber", "error", err)
		os.Exit(1)
	}
	defer func() { _ = subscriber.Close() }()
	// Publisher for the internal cancel endpoint (PublishCancel XADDs the cancel
	// signal to run:{rid}:cancel). The event stream is published by the Worker.
	publisher, err := streambridge.NewPublisher(stores.Redis, publisherOptions(res.Cfg))
	if err != nil {
		slog.Error("open streambridge publisher", "error", err)
		os.Exit(1)
	}
	defer func() { _ = publisher.Close() }()
	runStore := pg.NewRunStore(stores.PG.Pool)
	// Wire the run history store into the agent handler for the LogsTab
	// (add-web-agent-detail-tabs: GET /api/agents/:name/runs[/:rid]).
	agentHandler.SetAdminRunStore(runStore)
	sandboxHandler := extapi.NewHandler(runStore, run.NewCreator(runStore), extapi.HandlerConfig{
		Subscriber:   subscriber,
		CancelStore:  runStore,
		Publisher:    publisher,
		RBACStore:    rbacStore,
		WaitTimeout:  time.Duration(res.Cfg.Gateway.SSE.WaitTimeoutSeconds) * time.Second,
		HeartbeatGap: time.Duration(res.Cfg.Gateway.SSE.HeartbeatIntervalSeconds) * time.Second,
	})

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	evalStore := pg.NewEvalStore(stores.PG.Pool)
	evalHandler := evalhandler.NewHandler(evalStore, rbacMW, rbacStore, stores.Redis, evalhandler.HandlerConfig{
		Launcher: &evalRunLauncher{store: runStore},
	})
	// Quota management API (add-rate-limit-quota): GET/PUT/DELETE
	// /api/agents/:name/quota + GET .../usage + GET .../history. The cache is the
	// admin process's own 30s LRU (cross-process staleness with the gateway is
	// bounded by the same TTL; PUT/DELETE invalidate this process's cache).
	quotaStore := pg.NewQuotaStore(stores.PG.Pool)
	quotaCache := ratelimit.NewQuotaCache(quotaStore)
	quotaCounter := ratelimit.NewRedisCounter(stores.Redis.Client)
	quotaHandler := rlhandler.NewHandler(quotaCache, quotaStore, quotaStore, quotaCounter, rbacMW, rbacStore)
	// Admin user console (§5): /api/admin/users (list/grant-revoke/ban/soft-delete).
	// *pg.UserStore satisfies admin.UserStore; rbacMW guards the group with
	// RequirePlatformAdmin.
	adminUserHandler := adminhandler.NewHandler(userStore, rbacMW)
	mount := func(srv *httpserver.Server, g *gin.RouterGroup) {
		// Register the cancel metrics on the server's registry (owned by the
		// server, constructed after the handler).
		sandboxHandler.SetCancelRegistry(srv.Registry())
		// Public auth endpoints (login entry points + logout). These MUST NOT
		// sit behind the JWT middleware — they are the authentication entry.
		authHandler.Routes(g)
		// Public eval share endpoint (no JWT — token is the credential).
		evalHandler.RegisterShare(g)
		// JWT-protected endpoints. Team / model / plugin / agent routes register
		// here and guard their sub-groups with rbacMW.
		protected := g.Group("")
		protected.Use(jwtMW)
		// Avatar uploads: POST is JWT-protected, GET is public (login/share
		// pages render avatars without a session). Both mount on admin so they
		// share the ObjectStore wired above.
		uploadHandler.Register(protected, g)
		authHandler.MeRoute(protected)
		teamHandler.Register(protected)
		modelHandler.Register(protected)
		pluginHandler.Register(protected)
		agentHandler.Register(protected)
		credHandler.Register(protected)
		evalHandler.Register(protected)
		memoryHandler.Register(protected, rbacMW)
		quotaHandler.Register(protected)
		adminUserHandler.Register(protected)
		// Sandbox + join mount on the JWT group; sandbox is guarded by
		// RequireAgentRole(admin,write), join + cancel do their own inline RBAC.
		sandboxHandler.RegisterSandbox(protected, rbacMW)
		sandboxHandler.RegisterJoin(protected)
		sandboxHandler.RegisterCancel(protected)
	}

	srv := httpserver.New(httpserver.Admin, res.Cfg.HTTP.Admin, res.Cfg.App.Env, deps, mount)

	if err := srv.Run(ctx); err != nil {
		slog.Error("admin http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("admin shut down")
}
