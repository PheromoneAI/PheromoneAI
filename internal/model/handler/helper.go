// Package handler implements the admin HTTP handlers for the Team model pool
// subdomain: team_models CRUD with API-key encryption and masked preview. Routes
// mount on the JWT-protected group; sub-groups are guarded with
// rbac.RequireTeamRole (ARCHITECTURE §2 admin route table).
package handler

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// modelIDRandomBytes is the byte length fed to crypto.RandomBase62 for the
// `tm-<base62>` id. 6 bytes → ~8 base62 chars, low collision risk (retry on
// the rare PK clash).
const modelIDRandomBytes = 6

// defaultModelIDGen produces the random suffix of a model id.
func defaultModelIDGen() (string, error) {
	return crypto.RandomBase62(modelIDRandomBytes)
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation (the team_models(team_id,name) index). Used to retry model creation
// on an id collision and to surface a duplicate-name conflict.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" // unique_violation
	}
	return false
}

// toModelResponse maps a ModelRow to the API response, masking the decrypted
// API key. apiKeyPlain is the decrypted key computed by the caller; it is
// masked here and never placed on the response in any other form.
func toModelResponse(m model.ModelRow, apiKeyPlain string) model.ModelResponse {
	return model.ModelResponse{
		ID:                 m.ID,
		TeamID:             m.TeamID,
		Name:               m.Name,
		Provider:           m.Provider,
		ModelName:          m.ModelName,
		APIBaseURL:         m.APIBaseURL,
		APIKeyPreview:      model.MaskAPIKey(apiKeyPlain),
		DefaultMaxTokens:   m.DefaultMaxTokens,
		DefaultTemperature: m.DefaultTemperature,
		DefaultTopP:        m.DefaultTopP,
		RateLimitPerMin:    m.RateLimitPerMin,
		MaxTokensPerDay:    m.MaxTokensPerDay,
		Enabled:            m.Enabled,
		CreatedAt:          m.CreatedAt,
		UpdatedAt:          m.UpdatedAt,
	}
}
