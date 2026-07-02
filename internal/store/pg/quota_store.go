package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/ratelimit"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// Compile-time check that QuotaStore satisfies ratelimit.QuotaStore +
// ratelimit.HistoryStore.
var (
	_ ratelimit.QuotaStore   = (*QuotaStore)(nil)
	_ ratelimit.HistoryStore = (*QuotaStore)(nil)
)

// QuotaStore implements ratelimit.QuotaStore + ratelimit.HistoryStore against
// the agent_quotas + runs tables. Get returns DefaultQuotaConfig (no error) when
// no row exists; nullable limit columns map to 0 (unlimited) in QuotaConfig.
type QuotaStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewQuotaStore builds a QuotaStore over the given pool.
func NewQuotaStore(pool *pgxpool.Pool) *QuotaStore {
	return &QuotaStore{pool: pool, q: gen.New(pool)}
}

// Get returns the quota config for an agent. No row → DefaultQuotaConfig, nil.
func (s *QuotaStore) Get(ctx context.Context, agentID string) (ratelimit.QuotaConfig, error) {
	row, err := s.q.GetAgentQuota(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ratelimit.DefaultQuotaConfig(agentID), nil
		}
		return ratelimit.QuotaConfig{}, err
	}
	return quotaConfigFromRow(row), nil
}

// Upsert creates or updates the quota config (UPSERT on agent_id PK).
func (s *QuotaStore) Upsert(ctx context.Context, q ratelimit.QuotaConfig) error {
	window := string(q.TotalTokensWindow)
	if window == "" {
		window = string(ratelimit.WindowMonth) // NOT NULL DEFAULT 'month' + CHECK
	}
	return s.q.UpsertAgentQuota(ctx, gen.UpsertAgentQuotaParams{
		AgentID:            q.AgentID,
		TotalTokensLimit:   ptrInt64IfSet(q.TotalTokensLimit),
		TotalTokensWindow:  window,
		PerUserDailyLimit:  ptrInt32IfSet(int32Clamp(q.PerUserDailyLimit)),
		PerUserHourlyLimit: ptrInt32IfSet(int32Clamp(q.PerUserHourlyLimit)),
		RpmLimit:           ptrInt32IfSet(int32Clamp(q.RPMLimit)),
		SoftLimit:          q.SoftLimit,
		Enabled:            q.Enabled,
		UpdatedBy:          strPtrIf(q.UpdatedBy),
	})
}

// Delete removes the quota row (Agent returns to unlimited).
func (s *QuotaStore) Delete(ctx context.Context, agentID string) error {
	return s.q.DeleteAgentQuota(ctx, agentID)
}

// QuotaHistory returns the per-day usage aggregation (requests + tokens) from
// runs, excluding sandbox/eval runs (the SQL uses IS DISTINCT FROM).
func (s *QuotaStore) QuotaHistory(ctx context.Context, agentID string, days int) ([]ratelimit.HistoryPoint, error) {
	rows, err := s.q.QuotaHistory(ctx, gen.QuotaHistoryParams{
		AssistantID: agentID,
		Column2:     clampInt32(days),
	})
	if err != nil {
		return nil, err
	}
	out := make([]ratelimit.HistoryPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, ratelimit.HistoryPoint{
			Day:      tsTime(r.Day),
			Requests: r.Requests,
			Tokens:   r.Tokens,
		})
	}
	return out, nil
}

// quotaConfigFromRow maps the sqlc row to the domain config. NULL limits → 0
// (unlimited). total_tokens_window defaults to month if somehow empty.
func quotaConfigFromRow(row gen.AgentQuota) ratelimit.QuotaConfig {
	w := ratelimit.Window(row.TotalTokensWindow)
	if w == "" {
		w = ratelimit.WindowMonth
	}
	return ratelimit.QuotaConfig{
		AgentID:            row.AgentID,
		TotalTokensLimit:   int64ValOrZero(row.TotalTokensLimit),
		TotalTokensWindow:  w,
		PerUserDailyLimit:  int64FromInt32(row.PerUserDailyLimit),
		PerUserHourlyLimit: int64FromInt32(row.PerUserHourlyLimit),
		RPMLimit:           int64FromInt32(row.RpmLimit),
		SoftLimit:          row.SoftLimit,
		Enabled:            row.Enabled,
		UpdatedBy:          valOrEmpty(row.UpdatedBy),
	}
}

// int64FromInt32 widens a nullable int32 to int64 (0 when NULL) — the domain
// config uses int64 for all limits so RPM/per-user (int32 columns) compare
// against the same type as the BIGINT total_tokens.
func int64FromInt32(p *int32) int64 {
	if p == nil {
		return 0
	}
	return int64(*p)
}

// int32Clamp narrows an int64 limit to int32 for the INTEGER columns. Limits
// above MaxInt32 are clamped (a > 2B RPM/daily limit is effectively unlimited).
func int32Clamp(v int64) int32 {
	if v > int64(maxInt32) {
		return maxInt32
	}
	if v < 0 {
		return 0
	}
	return int32(v)
}

const maxInt32 = int32(^uint32(0) >> 1)

// tsTime is shared with eval_store (extracts time from pgtype.Timestamptz).
