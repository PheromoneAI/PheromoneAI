// Package httpserver assembles the shared HTTP server used by the admin and
// gateway binaries. Both build a *Server with their own Instance label, config,
// and (later) a business-route MountFunc; the middleware chain, error handling,
// health probes, metrics, and graceful shutdown are identical.
//
// The worker does NOT use this package — it has no business HTTP and runs a
// plain net/http mux (see internal/worker/probe.go).
package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/health"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/handler"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	agentmetrics "github.com/PheromoneAI/pheromoneai/internal/metrics"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// Instance labels which binary a Server belongs to. It is baked into metrics
// and logs so Grafana/Loki can slice admin vs gateway traffic.
type Instance string

const (
	Admin   Instance = "admin"
	Gateway Instance = "gateway"
)

// Deps carries the shared dependencies a Server needs. PG and Redis back the
// /ready probe; both satisfy health.Pinger via their Ping methods.
type Deps struct {
	PG    *pg.Client
	Redis *redisstore.Client
}

// healthDeps converts the store clients into the health.Deps the probe uses.
// Nil clients become nil Pingers (reported "skipped"), so a server can run
// before its stores are wired in tests.
func (d Deps) healthDeps() health.Deps {
	var pgPinger, redisPinger health.Pinger
	if d.PG != nil {
		pgPinger = d.PG
	}
	if d.Redis != nil {
		redisPinger = d.Redis
	}
	return health.Deps{PG: pgPinger, Redis: redisPinger}
}

// MountFunc assembles business routes onto a Server's root RouterGroup. It is
// nil during bootstrap (no business routes yet); later proposals supply it from
// cmd/admin or cmd/gateway main. Routes MUST follow the ownership table in
// openspec/ARCHITECTURE.md — admin gets /api/* (JWT), gateway gets /api/v1/* +
// /a2a/* + /share/* (Bearer/HMAC).
type MountFunc func(s *Server, g *gin.RouterGroup)

// Server is one HTTP server instance (admin or gateway). Construct with New;
// drive with Run(ctx); the ctx cancel triggers graceful Shutdown.
type Server struct {
	instance   Instance
	cfg        config.HTTPInstanceConfig
	env        string
	deps       Deps
	registry   *prometheus.Registry
	metrics    *middleware.Metrics
	engine     *gin.Engine
	httpServer *http.Server
}

// New builds a Server: sets gin mode, configures TrustedProxies, installs the
// middleware chain, mounts /health /ready /metrics, then invokes mount for
// business routes. The returned Server is ready to Run.
func New(instance Instance, cfg config.HTTPInstanceConfig, env string, deps Deps, mount MountFunc) *Server {
	if env == "production" {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	engine := gin.New()
	// Trust only configured proxies so a client cannot spoof X-Forwarded-For.
	// SetTrustedProxies(nil) trusts none; an empty list falls back to the
	// default (all), which we never want.
	proxies := cfg.TrustedProxies
	if len(proxies) == 0 {
		proxies = []string{"127.0.0.1"}
	}
	_ = engine.SetTrustedProxies(proxies)

	registry := prometheus.NewRegistry()
	// Standard Go runtime + process collectors (goroutines / heap / GC / FD /
	// CPU) give operators the same baseline on admin and gateway that the worker
	// probe server already exposes. Business metrics (middleware.Metrics below +
	// a2a/eval/quota/cancel/callback) register onto this same registry.
	agentmetrics.MustRegisterStandard(registry)
	metrics := middleware.NewMetrics(registry, string(instance))

	// Middleware chain order (see design.md): RequestID → Logging → Metrics →
	// CORS → Recover → BodyLimit → business. RequestID first so every line and
	// error carries the ID; Recover after Logging so panics are logged.
	engine.Use(
		middleware.RequestID(),
		middleware.Logging(string(instance)),
		metrics.Handler(),
		middleware.CORS(cfg.CORS),
		middleware.Recover(string(instance)),
		middleware.BodyLimit(cfg.MaxBodyBytes),
	)

	s := &Server{
		instance: instance,
		cfg:      cfg,
		env:      env,
		deps:     deps,
		registry: registry,
		metrics:  metrics,
		engine:   engine,
	}

	s.mountCommon()
	if mount != nil {
		mount(s, engine.Group(""))
	}

	s.httpServer = &http.Server{
		Addr:           cfg.Addr,
		Handler:        engine,
		ReadTimeout:    cfg.ReadTimeout,
		WriteTimeout:   cfg.WriteTimeout,
		IdleTimeout:    cfg.IdleTimeout,
		MaxHeaderBytes: cfg.MaxHeaderBytes,
	}
	return s
}

// Run serves HTTP until ctx is cancelled, then gracefully shuts down. It blocks
// the caller. On ctx cancel it gives in-flight requests up to ShutdownTimeout
// to finish, then force-closes remaining connections and logs how many were
// dropped. A bind failure (e.g. port in use) returns immediately.
func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		slog.Info("http server listening",
			"instance", string(s.instance),
			"addr", s.cfg.Addr,
		)
		if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err // bind or early serve failure
	case <-ctx.Done():
		return s.Shutdown(context.Background())
	}
}

// Shutdown stops accepting new connections and waits up to cfg.ShutdownTimeout
// for in-flight requests, then force-closes. It is safe to call from Run's ctx
// cancellation path or directly from a signal handler.
func (s *Server) Shutdown(ctx context.Context) error {
	timeout := s.cfg.ShutdownTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	slog.Info("http server shutting down",
		"instance", string(s.instance),
		"timeout", timeout.String(),
	)
	if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
		// Timeout (or worse): force-close so the process can exit.
		slog.Warn("http server graceful shutdown exceeded, force-closing",
			"instance", string(s.instance),
			"error", err.Error(),
		)
		_ = s.httpServer.Close()
		return err
	}
	return nil
}

// Engine exposes the underlying gin.Engine for advanced wiring (e.g. mounting
// routes that need access to the engine rather than a RouterGroup). Most
// business code should use the MountFunc's RouterGroup instead.
func (s *Server) Engine() *gin.Engine { return s.engine }

// Deps returns the server's dependencies so a MountFunc can hand them to
// handlers it constructs.
func (s *Server) Deps() Deps { return s.deps }

// Instance returns the admin/gateway label.
func (s *Server) Instance() Instance { return s.instance }

// Registry returns the server's private Prometheus registry. The /metrics
// handler serves from it; tests use it to assert on series.
func (s *Server) Registry() *prometheus.Registry { return s.registry }

// mountCommon registers the always-on /health, /ready, and /metrics routes.
// They sit at the root so both admin and gateway expose them identically.
func (s *Server) mountCommon() {
	s.engine.GET("/health", handler.Liveness)
	s.engine.GET("/ready", handler.Readiness(s.deps.healthDeps()))
	s.engine.GET("/metrics", gin.WrapH(promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})))
}
