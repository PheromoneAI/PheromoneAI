// Command admin is the entry point of the agentmesh admin binary.
//
// admin serves the B-side backoffice API (JWT domain): Team / Agent / Skill /
// MCP / credential management / evaluation / sandbox / platform administration.
// It is the high-frequency release track that follows the Web frontend.
package main

import (
	"log/slog"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/auth"
	"github.com/agentmesh/agentmesh/internal/bootstrap"
	"github.com/agentmesh/agentmesh/internal/config"
	"github.com/agentmesh/agentmesh/internal/httpserver"
	"github.com/agentmesh/agentmesh/internal/httpserver/middleware"
	"github.com/agentmesh/agentmesh/internal/rbac"
	"github.com/agentmesh/agentmesh/internal/store/pg"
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

	ctx, stop := bootstrap.SignalContext()
	defer stop()

	deps := httpserver.Deps{PG: stores.PG, Redis: stores.Redis}
	mount := func(_ *httpserver.Server, g *gin.RouterGroup) {
		// Public auth endpoints (login entry points + logout). These MUST NOT
		// sit behind the JWT middleware — they are the authentication entry.
		authHandler.Routes(g)
		// JWT-protected endpoints. Later proposals add /api/teams, /api/agents,
		// ... to this same protected group and guard sub-groups with rbacMW.
		protected := g.Group("")
		protected.Use(jwtMW)
		authHandler.MeRoute(protected)
		_ = rbacMW // wired into business handlers by add-team-management et al.
	}

	srv := httpserver.New(httpserver.Admin, res.Cfg.HTTP.Admin, res.Cfg.App.Env, deps, mount)

	if err := srv.Run(ctx); err != nil {
		slog.Error("admin http server exited with error", "error", err)
		os.Exit(1)
	}
	slog.Info("admin shut down")
}
