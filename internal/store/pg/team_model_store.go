package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// TeamModelStore implements model.Store against team_models / agents. It is the
// concrete implementation used by the admin binary's model handlers and the
// (Phase 6) worker loader.
//
// All reads/writes of api_key_encrypted are ciphertext; the store never sees
// plaintext — the handler encrypts on write and the loader decrypts on read.
type TeamModelStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewTeamModelStore builds a TeamModelStore against the given pool.
func NewTeamModelStore(pool *pgxpool.Pool) *TeamModelStore {
	return &TeamModelStore{pool: pool, q: gen.New(pool)}
}

// Compile-time check: *TeamModelStore satisfies model.Store.
var _ model.Store = (*TeamModelStore)(nil)

// CreateModel inserts a team_models row.
func (s *TeamModelStore) CreateModel(ctx context.Context, p model.CreateModelParams) (model.ModelRow, error) {
	row, err := s.q.CreateTeamModel(ctx, gen.CreateTeamModelParams{
		ID:                 p.ID,
		TeamID:             p.TeamID,
		Name:               p.Name,
		Provider:           p.Provider,
		ModelName:          p.ModelName,
		ApiBaseUrl:         ptrIfSet(p.APIBaseURL),
		ApiKeyEncrypted:    p.APIKeyEncrypted,
		DefaultMaxTokens:   p.DefaultMaxTokens,
		DefaultTemperature: float32(p.DefaultTemperature),
		DefaultTopP:        float32(p.DefaultTopP),
		RateLimitPerMin:    ptrInt32IfSet(p.RateLimitPerMin),
		MaxTokensPerDay:    ptrInt64IfSet(p.MaxTokensPerDay),
		Enabled:            p.Enabled,
		CreatedBy:          p.CreatedBy,
	})
	if err != nil {
		return model.ModelRow{}, err
	}
	return modelRowFromTeamModel(row), nil
}

// GetModel returns the model by id within team_id, or model.ErrModelNotFound.
func (s *TeamModelStore) GetModel(ctx context.Context, teamID, id string) (model.ModelRow, error) {
	row, err := s.q.GetTeamModelByID(ctx, gen.GetTeamModelByIDParams{ID: id, TeamID: teamID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ModelRow{}, model.ErrModelNotFound
		}
		return model.ModelRow{}, err
	}
	return modelRowFromTeamModel(row), nil
}

// GetModelByID returns the model by id with no team scoping (worker loader path).
func (s *TeamModelStore) GetModelByID(ctx context.Context, id string) (model.ModelRow, error) {
	row, err := s.q.GetTeamModelByIDUnscoped(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ModelRow{}, model.ErrModelNotFound
		}
		return model.ModelRow{}, err
	}
	return modelRowFromTeamModel(row), nil
}

// ListModels returns all models for a team.
func (s *TeamModelStore) ListModels(ctx context.Context, teamID string) ([]model.ModelRow, error) {
	rows, err := s.q.ListTeamModels(ctx, teamID)
	if err != nil {
		return nil, err
	}
	out := make([]model.ModelRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, modelRowFromTeamModel(r))
	}
	return out, nil
}

// UpdateModel applies a partial patch by loading the current row and writing a
// full-row UPDATE with changed fields substituted. Returns the updated row or
// model.ErrModelNotFound.
func (s *TeamModelStore) UpdateModel(ctx context.Context, teamID, id string, p model.UpdateModelParams) (model.ModelRow, error) {
	current, err := s.q.GetTeamModelByID(ctx, gen.GetTeamModelByIDParams{ID: id, TeamID: teamID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ModelRow{}, model.ErrModelNotFound
		}
		return model.ModelRow{}, err
	}

	name := current.Name
	if p.Name != nil {
		name = *p.Name
	}
	apiBaseURL := current.ApiBaseUrl
	if p.APIBaseURL != nil {
		apiBaseURL = ptrIfSet(*p.APIBaseURL)
	}
	apiKeyEncrypted := current.ApiKeyEncrypted
	if p.APIKeyEncrypted != nil {
		apiKeyEncrypted = *p.APIKeyEncrypted
	}
	maxTokens := current.DefaultMaxTokens
	if p.DefaultMaxTokens != nil {
		maxTokens = *p.DefaultMaxTokens
	}
	temperature := current.DefaultTemperature
	if p.DefaultTemperature != nil {
		temperature = float32(*p.DefaultTemperature)
	}
	topP := current.DefaultTopP
	if p.DefaultTopP != nil {
		topP = float32(*p.DefaultTopP)
	}
	rpm := current.RateLimitPerMin
	if p.RateLimitPerMin != nil {
		rpm = ptrInt32IfSet(*p.RateLimitPerMin)
	}
	tpd := current.MaxTokensPerDay
	if p.MaxTokensPerDay != nil {
		tpd = ptrInt64IfSet(*p.MaxTokensPerDay)
	}
	enabled := current.Enabled
	if p.Enabled != nil {
		enabled = *p.Enabled
	}

	row, err := s.q.UpdateTeamModel(ctx, gen.UpdateTeamModelParams{
		ID:                 id,
		TeamID:             teamID,
		Name:               name,
		ApiBaseUrl:         apiBaseURL,
		ApiKeyEncrypted:    apiKeyEncrypted,
		DefaultMaxTokens:   maxTokens,
		DefaultTemperature: temperature,
		DefaultTopP:        topP,
		RateLimitPerMin:    rpm,
		MaxTokensPerDay:    tpd,
		Enabled:            enabled,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ModelRow{}, model.ErrModelNotFound
		}
		return model.ModelRow{}, err
	}
	return modelRowFromTeamModel(row), nil
}

// DeleteModel physically deletes the row. Caller guards with CountAgentsUsingModel.
func (s *TeamModelStore) DeleteModel(ctx context.Context, teamID, id string) error {
	return s.q.DeleteTeamModel(ctx, gen.DeleteTeamModelParams{ID: id, TeamID: teamID})
}

// CountAgentsUsingModel returns the active agent count referencing the model.
func (s *TeamModelStore) CountAgentsUsingModel(ctx context.Context, modelID string) (int64, error) {
	mid := modelID
	return s.q.CountAgentsUsingModel(ctx, &mid)
}

// ListAgentsUsingModel returns up to 20 active agents referencing the model.
func (s *TeamModelStore) ListAgentsUsingModel(ctx context.Context, modelID string) ([]model.AgentRef, error) {
	mid := modelID
	rows, err := s.q.ListAgentsUsingModel(ctx, &mid)
	if err != nil {
		return nil, err
	}
	out := make([]model.AgentRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.AgentRef{AgentID: r.AgentID, Name: r.Name})
	}
	return out, nil
}

// modelRowFromTeamModel maps the sqlc row to the domain row. Nullable columns
// collapse to zero values; APIKeyEncrypted is carried (the loader decrypts it,
// the handler strips it from responses).
func modelRowFromTeamModel(t gen.TeamModel) model.ModelRow {
	return model.ModelRow{
		ID:                 t.ID,
		TeamID:             t.TeamID,
		Name:               t.Name,
		Provider:           t.Provider,
		ModelName:          t.ModelName,
		APIBaseURL:         valOrEmpty(t.ApiBaseUrl),
		APIKeyEncrypted:    t.ApiKeyEncrypted,
		DefaultMaxTokens:   t.DefaultMaxTokens,
		DefaultTemperature: float64(t.DefaultTemperature),
		DefaultTopP:        float64(t.DefaultTopP),
		RateLimitPerMin:    int32ValOrZero(t.RateLimitPerMin),
		MaxTokensPerDay:    int64ValOrZero(t.MaxTokensPerDay),
		Enabled:            t.Enabled,
		CreatedBy:          t.CreatedBy,
		CreatedAt:          t.CreatedAt.Time,
		UpdatedAt:          t.UpdatedAt.Time,
	}
}

// ptrInt32IfSet returns &v when v != 0, else nil (NULL). Used for the optional
// rate_limit_per_min column — 0 means "unset" at the domain layer.
func ptrInt32IfSet(v int32) *int32 {
	if v == 0 {
		return nil
	}
	return &v
}

// ptrInt64IfSet returns &v when v != 0, else nil (NULL). Used for the optional
// max_tokens_per_day column.
func ptrInt64IfSet(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

// int32ValOrZero dereferences a nullable int32; nil → 0.
func int32ValOrZero(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

// int64ValOrZero dereferences a nullable int64; nil → 0.
func int64ValOrZero(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
