// Command admin is the entry point of the agentmesh admin binary.
//
// admin serves the B-side backoffice API (JWT domain): Team / Agent / Skill /
// MCP / credential management / evaluation / sandbox / platform administration.
// It is the high-frequency release track that follows the Web frontend.
package main

import (
	"log/slog"
	"os"

	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/httpserver"
)

func main() {
	res := bootstrap.Run(config.ComponentAdmin, os.Args[1:], nil)

	stores := bootstrap.OpenStores(res.Cfg)
	defer stores.Shutdown()

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	// Business routes (MountFunc) are injected by later proposals
	// (add-team-management, add-agent-crud-lifecycle, ...). nil = common probes
	// only until then.
	srv := httpserver.New(httpserver.Admin, res.Cfg.HTTP.Admin, res.Cfg.App.Env, deps, nil)

	if err := srv.Run(ctx); err != nil {
		slog.Error("admin http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("admin shut down")
}
