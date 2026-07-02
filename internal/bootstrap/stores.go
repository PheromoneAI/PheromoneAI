package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// Stores holds the open PG and Redis clients. Components that need data access
// (admin/gateway/worker/cronjobs) call OpenStores after Run; Shutdown closes
// both in reverse order.
type Stores struct {
	PG    *pg.Client
	Redis *redisstore.Client
}

// OpenStores opens the PG and Redis clients against the loaded config, failing
// fast (exit 1) if either is unreachable. PG is opened first because Redis-only
// operation is not useful in pheromoneai (every Redis consumer also reads PG).
func OpenStores(cfg *config.Config) *Stores {
	ctx := context.Background()

	pgClient, err := pg.Open(ctx, cfg.Database)
	if err != nil {
		exit1("open postgres: %v", err)
	}

	redisClient, err := redisstore.Open(ctx, cfg.Redis)
	if err != nil {
		pgClient.Close()
		exit1("open redis: %v", err)
	}

	return &Stores{PG: pgClient, Redis: redisClient}
}

// Shutdown closes PG and Redis, honoring the shared 30s drain deadline. It is
// safe to call from a signal handler. Redis closes first (event bus drains
// faster), then PG.
func (s *Stores) Shutdown() {
	if s == nil {
		return
	}
	if s.Redis != nil {
		_ = s.Redis.Close()
	}
	if s.PG != nil {
		s.PG.Close()
	}
}

// SignalContext returns a context cancelled on SIGTERM/SIGINT, plus a stop
// function that restores the default Go signal behavior. Components use this to
// drive their main loop and trigger Shutdown on termination.
func SignalContext() (ctx context.Context, stop context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-sigCh
		slog.Info("shutdown signal received", "signal", sig.String())
		cancel()
	}()
	return ctx, func() {
		signal.Stop(sigCh)
		cancel()
	}
}

// exit1 prints a message to stderr and exits with code 1 (runtime/startup
// connection failure), distinct from exit 2 (config invalid).
func exit1(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}
