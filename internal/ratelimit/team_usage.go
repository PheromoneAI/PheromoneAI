package ratelimit

import (
	"context"
	"time"
)

// TeamAgentUsage is one agent's slice of a team's usage roll-up. Calls and
// TotalTokens come from the runs table (windowed); QuotaLimit is the agent's
// RPM limit from agent_quotas (0 = unlimited); RPMCurrent is filled by the
// handler from the Redis counter (left 0 when no counter is wired).
type TeamAgentUsage struct {
	AgentID     string
	Name        string
	Calls       int64
	TotalTokens int64
	RPMCurrent  int64
	QuotaLimit  int64
}

// TeamTrendPoint is one day of the team usage trend (UTC day).
type TeamTrendPoint struct {
	Date        time.Time
	Calls       int64
	TotalTokens int64
}

// TeamUsage is the aggregated usage of every active agent under a team, over a
// fixed lookback window. Agents are ordered by Calls descending by the store;
// Trend is ordered by Date ascending.
type TeamUsage struct {
	TeamID      string
	WindowDays  int
	TotalCalls  int64
	TotalTokens int64
	Agents      []TeamAgentUsage
	Trend       []TeamTrendPoint
}

// TeamUsageStore aggregates usage across all active agents in a team. The pg
// implementation lives in internal/store/pg; declaring the interface here keeps
// ratelimit free of a pg import and lets the team handler depend on the
// abstraction (no worker↔ratelimit cycle, same pattern as QuotaStore).
//
// RPMCurrent is intentionally NOT read here — the Redis counter is a concrete
// *RedisCounter owned by the handler, which fills that field after the store
// returns the PG-sourced numbers.
type TeamUsageStore interface {
	// GetTeamUsage aggregates runs (calls/tokens by agent + per-day trend) and
	// quota limits for every active (non-soft-deleted) agent under teamID, over
	// the last windowDays days. A team with no agents returns an empty TeamUsage
	// (zero totals, nil slices), not an error.
	GetTeamUsage(ctx context.Context, teamID string, windowDays int) (TeamUsage, error)
}
