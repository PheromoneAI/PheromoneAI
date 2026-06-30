package cronjobs

import (
	"context"

	"github.com/pgvector/pgvector-go"
)

// Store is the persistence surface the 7 cronjob tasks need, defined consumer-
// side (same pattern as worker.WorkerStore / memory.Store) so internal/cronjobs
// does not import internal/store/pg (which would create a cycle when pg imports
// cronjobs to satisfy the interface — it does not, but the consumer-side pattern
// keeps the direction clean and matches the codebase). The pg implementation
// lives in internal/store/pg/cronjob_store.go.
//
// Methods map 1:1 to the cronjobs.sql queries, except PruneFactsByCount which
// is hand-written SQL (sqlc cannot parse ROW_NUMBER aliases inside a DELETE
// predicate, so the over-cap SELECT is issued via pool.Query and the ids are
// deleted via DeleteMemoriesByIDs).
type Store interface {
	// worker_heartbeat_timeout
	ResetStaleRunningRuns(ctx context.Context, seconds float64) ([]string, error)

	// agent_purge
	SelectPurgeableAgents(ctx context.Context, days, batchSize int32) ([]string, error)
	// PurgeAgent physically deletes one agent and all its non-CASCADE children
	// (runs/run_events/agent_memories) in a single transaction, then the agent
	// row (CASCADE clears agent_api_tokens/skills/mcp_servers/members/quotas).
	// Transactional so a mid-purge failure leaves no orphans.
	PurgeAgent(ctx context.Context, agentID string) (purgedRuns, purgedMemories int64, err error)

	// team_purge
	PurgeSoftDeletedTeams(ctx context.Context, days int32) ([]string, error)

	// memory_retention
	PruneFactsByCount(ctx context.Context, maxPerUserAgent int32) ([]int64, error)
	PruneFactsByAge(ctx context.Context, minConfidence float64, ageDays int32) ([]int64, error)
	PruneExpiredMemories(ctx context.Context) ([]int64, error)
	DeleteMemoriesByIDs(ctx context.Context, ids []int64) error

	// memory_vector_dedup
	SelectDistinctFactUserAgent(ctx context.Context) ([]UserAgent, error)
	SelectFactPairsForDedup(ctx context.Context, uid, agentID string) ([]FactPair, error)
	DeleteMemory(ctx context.Context, id int64) error

	// eval_share_cleanup
	PurgeExpiredShareLinks(ctx context.Context, days int32) ([]string, error)

	// a2a_session_gc
	SelectStaleA2ASessions(ctx context.Context, days, batchSize int32) ([]string, error)
	DeleteCheckpoint(ctx context.Context, threadID string) error
}

// UserAgent is a (uid, agent_id) group with at least one fact, for vector dedup.
type UserAgent struct {
	UID     string
	AgentID string
}

// PurgeAgentResult is the count of rows PurgeAgent removed from the non-CASCADE
// child tables (runs + agent_memories), for the audit log.
type PurgeAgentResult struct {
	PurgedRuns     int64
	PurgedMemories int64
}

// FactPair is one fact row with its embedding + confidence, for pairwise cosine
// comparison within a (uid, agent_id) group.
type FactPair struct {
	ID         int64
	Embedding  pgvector.Vector
	Confidence float64
}
