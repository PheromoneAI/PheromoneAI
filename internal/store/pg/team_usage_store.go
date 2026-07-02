package pg

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
)

// Compile-time check that QuotaStore also satisfies ratelimit.TeamUsageStore.
// GetTeamUsage is implemented on *QuotaStore (it already owns the runs +
// agent_quotas aggregation patterns via QuotaHistory); the team handler depends
// on the ratelimit.TeamUsageStore abstraction.
var _ ratelimit.TeamUsageStore = (*QuotaStore)(nil)

// teamAgentInfo is an active (non-soft-deleted) agent under a team: its id +
// name, used to drive the per-agent usage roll-up.
type teamAgentInfo struct {
	id   string
	name string
}

// GetTeamUsage aggregates usage across every active (non-soft-deleted) agent
// under teamID over the last windowDays days:
//
//   - agents: per-agent calls + total_tokens from runs (sandbox/eval excluded),
//     joined with agent_quotas.rpm_limit for the quota_limit field;
//   - trend:  per-day calls + total_tokens across the whole team;
//   - totals: window-wide sums.
//
// A team with no active agents returns an empty TeamUsage (zero totals, nil
// Agents/Trend), not an error (spec: team 无 agent). The SQL uses ANY($n::text[])
// so the agent-id list binds as a single array parameter rather than a
// dynamically expanded IN list.
func (s *QuotaStore) GetTeamUsage(ctx context.Context, teamID string, windowDays int) (ratelimit.TeamUsage, error) {
	days := clampInt32(windowDays)
	if days < 1 {
		days = 30
	}
	out := ratelimit.TeamUsage{TeamID: teamID, WindowDays: int(days)}

	agents, err := s.loadTeamAgents(ctx, teamID)
	if err != nil {
		return ratelimit.TeamUsage{}, err
	}
	if len(agents) == 0 {
		// Empty team → empty structure (spec: team 无 agent).
		return out, nil
	}

	ids := make([]string, len(agents))
	for i, a := range agents {
		ids[i] = a.id
	}

	agg, err := s.loadTeamRunAgg(ctx, ids, days)
	if err != nil {
		return ratelimit.TeamUsage{}, err
	}
	rpmLimit, err := s.loadTeamQuotaLimits(ctx, ids)
	if err != nil {
		return ratelimit.TeamUsage{}, err
	}

	// Assemble per-agent usage (every active agent, even one with zero runs in
	// the window). RPMCurrent is left 0 here; the handler fills it from Redis.
	out.Agents = make([]ratelimit.TeamAgentUsage, 0, len(agents))
	for _, a := range agents {
		r := agg[a.id]
		out.Agents = append(out.Agents, ratelimit.TeamAgentUsage{
			AgentID:     a.id,
			Name:        a.name,
			Calls:       r.calls,
			TotalTokens: r.tokens,
			QuotaLimit:  rpmLimit[a.id],
		})
		out.TotalCalls += r.calls
		out.TotalTokens += r.tokens
	}
	// Sort agents by Calls descending (spec: 按 calls 降序). Stable so agents with
	// equal calls keep name order.
	sortTeamAgentsByCallsDesc(out.Agents)

	out.Trend, err = s.loadTeamTrend(ctx, ids, days)
	if err != nil {
		return ratelimit.TeamUsage{}, err
	}
	return out, nil
}

// loadTeamAgents returns the active (non-soft-deleted) agents under teamID
// (id + name), ordered by name ascending so the per-agent roll-up is stable.
func (s *QuotaStore) loadTeamAgents(ctx context.Context, teamID string) ([]teamAgentInfo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT agent_id, name
		FROM agents
		WHERE team_id = $1 AND deleted_at IS NULL
		ORDER BY name ASC;
	`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []teamAgentInfo
	for rows.Next() {
		var ai teamAgentInfo
		if err := rows.Scan(&ai.id, &ai.name); err != nil {
			return nil, err
		}
		out = append(out, ai)
	}
	return out, rows.Err()
}

// teamRunAgg is the per-agent runs aggregation (calls + total_tokens).
type teamRunAgg struct {
	calls  int64
	tokens int64
}

// loadTeamRunAgg aggregates runs (calls + total_tokens) per agent over the last
// days days, excluding sandbox/eval runs. Returns a map keyed by agent_id;
// agents with no runs in the window are absent (the caller treats missing as
// zero). Uses ANY($1::text[]) so the id list binds as one array parameter.
func (s *QuotaStore) loadTeamRunAgg(ctx context.Context, ids []string, days int32) (map[string]teamRunAgg, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT assistant_id,
		       COUNT(*)::bigint                        AS calls,
		       COALESCE(SUM(total_tokens), 0)::bigint  AS tokens
		FROM runs
		WHERE assistant_id = ANY($1::text[])
		  AND created_at >= NOW() - make_interval(days => $2::int)
		  AND metadata_json->>'sandbox' IS DISTINCT FROM 'true'
		  AND metadata_json->>'eval' IS DISTINCT FROM 'true'
		GROUP BY assistant_id;
	`, ids, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]teamRunAgg, len(ids))
	for rows.Next() {
		var id string
		var r teamRunAgg
		if err := rows.Scan(&id, &r.calls, &r.tokens); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// loadTeamQuotaLimits reads rpm_limit per agent from agent_quotas. Agents with
// no row (or NULL rpm_limit) are absent → the caller maps them to 0
// (unlimited). 0 means "no row / unlimited" per the schema semantics.
func (s *QuotaStore) loadTeamQuotaLimits(ctx context.Context, ids []string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT agent_id, COALESCE(rpm_limit, 0)::bigint
		FROM agent_quotas
		WHERE agent_id = ANY($1::text[]);
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64, len(ids))
	for rows.Next() {
		var id string
		var lim int64
		if err := rows.Scan(&id, &lim); err != nil {
			return nil, err
		}
		out[id] = lim
	}
	return out, rows.Err()
}

// loadTeamTrend aggregates runs (calls + total_tokens) per UTC day across the
// whole team over the last days days, excluding sandbox/eval runs. Ordered by
// day ascending.
func (s *QuotaStore) loadTeamTrend(ctx context.Context, ids []string, days int32) ([]ratelimit.TeamTrendPoint, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT date_trunc('day', created_at)::timestamptz AS day,
		       COUNT(*)::bigint                        AS calls,
		       COALESCE(SUM(total_tokens), 0)::bigint  AS tokens
		FROM runs
		WHERE assistant_id = ANY($1::text[])
		  AND created_at >= NOW() - make_interval(days => $2::int)
		  AND metadata_json->>'sandbox' IS DISTINCT FROM 'true'
		  AND metadata_json->>'eval' IS DISTINCT FROM 'true'
		GROUP BY day
		ORDER BY day ASC;
	`, ids, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ratelimit.TeamTrendPoint
	for rows.Next() {
		var day pgtype.Timestamptz
		var calls, tokens int64
		if err := rows.Scan(&day, &calls, &tokens); err != nil {
			return nil, err
		}
		out = append(out, ratelimit.TeamTrendPoint{
			Date:        tsTime(day),
			Calls:       calls,
			TotalTokens: tokens,
		})
	}
	return out, rows.Err()
}

// sortTeamAgentsByCallsDesc sorts agents by Calls descending, stable on equal
// calls. N is the team's active agent count (small), so a simple insertion sort
// is fine and avoids pulling in sort.Slice for a closed set.
func sortTeamAgentsByCallsDesc(s []ratelimit.TeamAgentUsage) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1].Calls < s[j].Calls; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}
