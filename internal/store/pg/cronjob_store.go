package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/cronjobs"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// Compile-time check: CronjobStore satisfies cronjobs.Store.
var _ cronjobs.Store = (*CronjobStore)(nil)

// CronjobStore implements cronjobs.Store against the cronjobs.sql queries. It
// holds the pool for PruneFactsByCount (hand-written CTE that sqlc cannot parse)
// and for future transactional use; the rest delegate to gen.Queries.
type CronjobStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewCronjobStore builds a CronjobStore over the given pool.
func NewCronjobStore(pool *pgxpool.Pool) *CronjobStore {
	return &CronjobStore{pool: pool, q: gen.New(pool)}
}

// ResetStaleRunningRuns flips stale running runs back to pending.
func (s *CronjobStore) ResetStaleRunningRuns(ctx context.Context, seconds float64) ([]string, error) {
	return s.q.ResetStaleRunningRuns(ctx, seconds)
}

// SelectPurgeableAgents returns up to batchSize agent_ids soft-deleted more
// than days ago.
func (s *CronjobStore) SelectPurgeableAgents(ctx context.Context, days, batchSize int32) ([]string, error) {
	return s.q.SelectPurgeableAgents(ctx, gen.SelectPurgeableAgentsParams{
		Days:      days,
		BatchSize: batchSize,
	})
}

// PurgeAgent physically deletes one agent and its non-CASCADE children in a
// single transaction. Order matters: run_events (by run membership) → runs →
// agent_memories → agents (CASCADE clears tokens/skills/mcp/members/quotas).
// Returns the count of deleted runs + memories for the audit log. On any step
// error the transaction rolls back, leaving the agent and its children intact
// for the next cronjob run to retry.
func (s *CronjobStore) PurgeAgent(ctx context.Context, agentID string) (int64, int64, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, 0, fmt.Errorf("begin purge tx for %s: %w", agentID, err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // committed below on success
	q := gen.New(tx)

	if err := q.DeleteRunEventsByAssistant(ctx, agentID); err != nil {
		return 0, 0, fmt.Errorf("delete run_events for %s: %w", agentID, err)
	}
	purgedRuns, err := q.DeleteRunsByAssistant(ctx, agentID)
	if err != nil {
		return 0, 0, fmt.Errorf("delete runs for %s: %w", agentID, err)
	}
	purgedMemories, err := q.DeleteMemoriesByAssistant(ctx, agentID)
	if err != nil {
		return 0, 0, fmt.Errorf("delete agent_memories for %s: %w", agentID, err)
	}
	if err := q.DeleteAgent(ctx, agentID); err != nil {
		return 0, 0, fmt.Errorf("delete agent %s: %w", agentID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit purge tx for %s: %w", agentID, err)
	}
	return purgedRuns, purgedMemories, nil
}

// PurgeSoftDeletedTeams physically deletes soft-deleted teams with no remaining
// agents, returning the cleared team_ids.
func (s *CronjobStore) PurgeSoftDeletedTeams(ctx context.Context, days int32) ([]string, error) {
	return s.q.PurgeSoftDeletedTeams(ctx, days)
}

// PruneFactsByCount returns the ids of facts that fall outside the top-N per
// (uid, agent_id). Hand-written because sqlc cannot resolve the ROW_NUMBER `rn`
// alias inside a DELETE/SELECT predicate. The caller deletes the ids via
// DeleteMemoriesByIDs in the same transaction.
func (s *CronjobStore) PruneFactsByCount(ctx context.Context, maxPerUserAgent int32) ([]int64, error) {
	const q = `
WITH ranked AS (
    SELECT id, ROW_NUMBER() OVER (
        PARTITION BY uid, agent_id
        ORDER BY confidence DESC, last_accessed_at DESC NULLS LAST
    ) AS rn
    FROM agent_memories
    WHERE memory_type = 'fact'
)
SELECT id FROM ranked WHERE rn > $1`
	rows, err := s.pool.Query(ctx, q, maxPerUserAgent)
	if err != nil {
		return nil, fmt.Errorf("prune facts by count: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan fact id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PruneFactsByAge deletes low-confidence facts not accessed within the age
// window, returning the deleted ids.
func (s *CronjobStore) PruneFactsByAge(ctx context.Context, minConfidence float64, ageDays int32) ([]int64, error) {
	return s.q.PruneFactsByAge(ctx, gen.PruneFactsByAgeParams{
		MinConfidence: minConfidence,
		AgeDays:       ageDays,
	})
}

// PruneExpiredMemories deletes memories whose expires_at has passed.
func (s *CronjobStore) PruneExpiredMemories(ctx context.Context) ([]int64, error) {
	return s.q.PruneExpiredMemories(ctx)
}

// DeleteMemoriesByIDs batch-deletes the given fact ids.
func (s *CronjobStore) DeleteMemoriesByIDs(ctx context.Context, ids []int64) error {
	return s.q.DeleteMemoriesByIDs(ctx, ids)
}

// SelectDistinctFactUserAgent enumerates (uid, agent_id) groups with facts.
func (s *CronjobStore) SelectDistinctFactUserAgent(ctx context.Context) ([]cronjobs.UserAgent, error) {
	rows, err := s.q.SelectDistinctFactUserAgent(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]cronjobs.UserAgent, 0, len(rows))
	for _, r := range rows {
		out = append(out, cronjobs.UserAgent{UID: r.Uid, AgentID: r.AgentID})
	}
	return out, nil
}

// SelectFactPairsForDedup loads one (uid, agent_id) group's facts with embeddings.
func (s *CronjobStore) SelectFactPairsForDedup(ctx context.Context, uid, agentID string) ([]cronjobs.FactPair, error) {
	rows, err := s.q.SelectFactPairsForDedup(ctx, gen.SelectFactPairsForDedupParams{
		Uid:     uid,
		AgentID: agentID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]cronjobs.FactPair, 0, len(rows))
	for _, r := range rows {
		if r.Embedding == nil {
			continue // WHERE embedding IS NOT NULL guards this, but defend nil.
		}
		out = append(out, cronjobs.FactPair{
			ID:         r.ID,
			Embedding:  *r.Embedding,
			Confidence: r.Confidence,
		})
	}
	return out, nil
}

// DeleteMemory deletes one fact by id.
func (s *CronjobStore) DeleteMemory(ctx context.Context, id int64) error {
	return s.q.DeleteMemory(ctx, id)
}

// PurgeExpiredShareLinks deletes eval share links past their grace window.
func (s *CronjobStore) PurgeExpiredShareLinks(ctx context.Context, days int32) ([]string, error) {
	return s.q.PurgeExpiredShareLinks(ctx, days)
}

// SelectStaleA2ASessions returns distinct thread_ids of stale a2a sessions.
func (s *CronjobStore) SelectStaleA2ASessions(ctx context.Context, days, batchSize int32) ([]string, error) {
	return s.q.SelectStaleA2ASessions(ctx, gen.SelectStaleA2ASessionsParams{
		Days:      days,
		BatchSize: batchSize,
	})
}

// DeleteCheckpoint clears one eino checkpoint blob by id (== thread_id).
func (s *CronjobStore) DeleteCheckpoint(ctx context.Context, threadID string) error {
	return s.q.DeleteCheckpoint(ctx, threadID)
}
