package handler

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// defaultTeamIDGen produces the random suffix of a team_id: base62 of
// teamIDRandomBytes bytes (design: team-{nanoid(8)} style).
func defaultTeamIDGen() (string, error) {
	return crypto.RandomBase62(teamIDRandomBytes)
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation. Used to retry team creation on the (astronomically rare) base62 id
// collision rather than surfacing a 500.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" // unique_violation
	}
	return false
}
