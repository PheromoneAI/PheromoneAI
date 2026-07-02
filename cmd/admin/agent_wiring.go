package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	agenthandler "github.com/PheromoneAI/pheromoneai/internal/agent/handler"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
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

// cardRebuilder adapts a2a.MaybeRebuildAgentCard + AgentStore.UpdateAgentCard to
// the agent handler's CardRebuilder interface. Defined here so the agent handler
// stays decoupled from internal/a2a. RebuildCard is best-effort (the a2a helper
// logs a WARN on failure and keeps the old card), so it never blocks the caller.
type cardRebuilder struct {
	store a2a.CardEndpointStore
	base  string
}

func (c *cardRebuilder) RebuildCard(ctx context.Context, agentID string) {
	old, _ := c.store.GetAgentForCard(ctx, agentID)
	card := a2a.MaybeRebuildAgentCard(ctx, c.store, agentID, c.base, old.Card)
	_ = c.store.UpdateAgentCard(ctx, agentID, card)
}

// newAgentHandler wires the Agent handler: pg.AgentStore + shared rbac + the
// plugin group lister (for PATCH tool_groups validation) + the A2A card
// rebuilder (publish / PATCH of card-bearing fields refreshes agents.agent_card).
// The invalidator is nil on admin (the worker owns the loader); the agent handler
// still publishes cross-process invalidation via Redis so worker caches drop.
// creds is the real credentials.Hook (mints AK/SK + default bearer inside the
// publish tx).
func newAgentHandler(pool *pgxpool.Pool, rbacMW *rbac.RBAC, rbacStore rbac.Store, rdb *redisstore.Client, cipher *crypto.Cipher, gatewayBase string) *agenthandler.Handler {
	agentStore := pg.NewAgentStore(pool)
	credStore := pg.NewCredentialStore(pool, cipher)
	credsHook := credentials.NewHook(credStore, cipher)
	return agenthandler.NewHandler(agentStore, rbacMW, rbacStore, nil, rdb, credsHook, agenthandler.HandlerConfig{
		Groups:        pluginGroupLister{},
		CardRebuilder: &cardRebuilder{store: agentStore, base: gatewayBase},
	})
}
