package handler

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// timeRFC3339 is the timestamp format used in API responses (UTC, RFC3339).
const timeRFC3339 = time.RFC3339

// nowFn returns the current time. It is a package-level var so tests can stub
// it for deterministic export timestamps.
var nowFn = time.Now

// defaultAgentIDGen produces the random suffix of an agent_id: base62 of
// agentIDRandomBytes bytes (design: agent-{nanoid(8)} style).
func defaultAgentIDGen() (string, error) {
	return crypto.RandomBase62(agentIDRandomBytes)
}

// clampMaxConcurrent clamps an int to the agents.max_concurrent_subagents
// INTEGER range (gosec G115: int→int32). Negative values become 0; values over
// the int32 ceiling become the ceiling. Business validation (sanity ceiling)
// happens upstream.
func clampMaxConcurrent(v int) int32 {
	if v < 0 {
		return 0
	}
	if v > 2147483647 {
		return 2147483647
	}
	return int32(v)
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation. The create/duplicate/import paths rely on the (team_id, name)
// partial-unique index to detect a name clash rather than pre-SELECTing (which
// would race); a 23505 maps to 409 agent_name_taken.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" // unique_violation
	}
	return false
}

// validateToolGroups reports ErrToolGroupUnknown when any named group is not
// registered. Skipped (nil-check) when no group lister is wired (tests).
func (h *Handler) validateToolGroups(groups []string) error {
	if h.groups == nil {
		return nil
	}
	known := make(map[string]bool, 0)
	for _, n := range h.groups.ListGroupNames() {
		known[n] = true
	}
	var unknown []string
	for _, g := range groups {
		if !known[g] {
			unknown = append(unknown, g)
		}
	}
	if len(unknown) > 0 {
		return agent.ErrToolGroupUnknown.WithDetail("unknown", unknown)
	}
	return nil
}
