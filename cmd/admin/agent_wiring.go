package main

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agentmesh/agentmesh/internal/agent/credentials"
	agenthandler "github.com/agentmesh/agentmesh/internal/agent/handler"
	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/internal/plugin"
	"github.com/agentmesh/agentmesh/internal/rbac"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	redisstore "github.com/agentmesh/agentmesh/internal/store/redis"
)

// pluginGroupLister adapts plugin.ListGroups to the agent handler's
// ToolGroupLister interface (which returns only the names). Defined here in
// cmd/admin so the agent handler stays decoupled from internal/plugin.
type pluginGroupLister struct{}

func (pluginGroupLister) ListGroupNames() []string {
	groups := plugin.ListGroups()
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
	}
	return names
}

// newAgentHandler wires the Agent handler: pg.AgentStore + shared rbac + the
// plugin group lister (for PATCH tool_groups validation). The invalidator is
// nil on admin (the worker owns the loader); the agent handler still publishes
// cross-process invalidation via Redis so worker caches drop. creds is the real
// credentials.Hook (mints AK/SK + default bearer inside the publish tx).
func newAgentHandler(pool *pgxpool.Pool, rbacMW *rbac.RBAC, rbacStore rbac.Store, rdb *redisstore.Client, cipher *crypto.Cipher) *agenthandler.Handler {
	agentStore := pg.NewAgentStore(pool)
	credStore := pg.NewCredentialStore(pool, cipher)
	credsHook := credentials.NewHook(credStore, cipher)
	return agenthandler.NewHandler(agentStore, rbacMW, rbacStore, nil, rdb, credsHook, agenthandler.HandlerConfig{
		Groups: pluginGroupLister{},
	})
}
