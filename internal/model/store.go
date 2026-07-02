package model

import (
	"context"
	"errors"
	"time"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Provider constants mirror the built-in providers registered by
// RegisterAllBuiltinProviders. The team_models.provider column stores one of
// these (or a future custom provider key).
const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
	ProviderQwen      = "qwen"
)

// Domain error codes. Each maps to a fixed HTTP status via httperr.New. The
// handler attaches detail (e.g. agents list on model_in_use) per-call.
var (
	ErrInvalidProvider   = httperr.New(400, "invalid_provider", "provider is not registered")
	ErrProviderImmutable = httperr.New(400, "provider_immutable", "provider cannot be changed; create a new model instead")
	ErrInvalidRequest    = httperr.New(400, "invalid_request", "request body is invalid")
	ErrModelNotFound     = httperr.New(404, "model_not_found", "model not found")
	ErrModelInUse        = httperr.New(409, "model_in_use", "model is referenced by agents; remove or migrate them first")
)

// Field-length bounds matching the 0008 columns.
const (
	NameMaxLen      = 128
	ProviderMaxLen  = 32
	ModelNameMaxLen = 128
	BaseURLMaxLen   = 512
	IDPrefix        = "tm-"
)

// DefaultMaxTokens / DefaultTemperature / DefaultTopP are the fallbacks applied
// when a request omits them; they also seed the team_models columns.
const (
	DefaultMaxTokens   = 4096
	DefaultTemperature = 0.7
	DefaultTopP        = 1.0
)

// ModelRow is a team_models row. APIKeyEncrypted is the AES-256-GCM ciphertext;
// it MUST NOT be serialized into any API response (the handler strips it and
// emits api_key_preview instead). Enabled is the on/off toggle; LoadModel
// rejects disabled rows.
type ModelRow struct {
	ID                 string
	TeamID             string
	Name               string
	Provider           string
	ModelName          string
	APIBaseURL         string // "" when NULL
	APIKeyEncrypted    string // ciphertext; never serialize to clients
	DefaultMaxTokens   int32
	DefaultTemperature float64
	DefaultTopP        float64
	RateLimitPerMin    int32 // 0 when NULL
	MaxTokensPerDay    int64 // 0 when NULL
	Enabled            bool
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// CreateModelParams carries the fields needed to insert a model. APIKeyEncrypted
// is already-encrypted ciphertext (the handler encrypts before calling).
type CreateModelParams struct {
	ID                 string
	TeamID             string
	Name               string
	Provider           string
	ModelName          string
	APIBaseURL         string // "" → NULL
	APIKeyEncrypted    string
	DefaultMaxTokens   int32
	DefaultTemperature float64
	DefaultTopP        float64
	RateLimitPerMin    int32 // 0 → NULL
	MaxTokensPerDay    int64 // 0 → NULL
	Enabled            bool
	CreatedBy          string
}

// UpdateModelParams is a partial patch. Pointer fields are applied only when
// non-nil; the zero value of a non-nil pointer clears/sets as noted. APIKeyEncrypted
// is set only when the request rotates the key (handler decides).
type UpdateModelParams struct {
	Name               *string
	APIBaseURL         *string // nil = unchanged; non-nil "" clears to NULL
	APIKeyEncrypted    *string // nil = unchanged; non-nil = rotated ciphertext
	DefaultMaxTokens   *int32
	DefaultTemperature *float64
	DefaultTopP        *float64
	RateLimitPerMin    *int32 // nil = unchanged; non-nil 0 → NULL
	MaxTokensPerDay    *int64 // nil = unchanged; non-nil 0 → NULL
	Enabled            *bool
}

// AgentRef is a lightweight agent reference for the model_in_use 409 body
// (deleted-prevention check). Limited to 20 rows.
type AgentRef struct {
	AgentID string `json:"agent_id"`
	Name    string `json:"name"`
}

// Store is the persistence interface for the model subdomain, defined here at
// the consumer and implemented by internal/store/pg. Methods that mutate are
// separate from reads so the handler can interleave guard checks (existence,
// in-use count) between lookups and writes.
type Store interface {
	// CreateModel inserts a team_models row.
	CreateModel(ctx context.Context, p CreateModelParams) (ModelRow, error)
	// GetModel returns the model by id (within team_id for scoping), or
	// ErrModelNotFound. Used by admin handlers where the team context is known.
	GetModel(ctx context.Context, teamID, id string) (ModelRow, error)
	// GetModelByID returns the model by id with no team scoping. Used by the
	// worker loader, which resolves agent → model by id alone (the agent row
	// already pins the team). Admin handlers MUST prefer the scoped GetModel.
	GetModelByID(ctx context.Context, id string) (ModelRow, error)
	// ListModels returns all models for a team.
	ListModels(ctx context.Context, teamID string) ([]ModelRow, error)
	// UpdateModel applies a partial patch; returns the updated row or
	// ErrModelNotFound.
	UpdateModel(ctx context.Context, teamID, id string, p UpdateModelParams) (ModelRow, error)
	// DeleteModel physically deletes the row. Caller guards with
	// CountAgentsUsingModel first.
	DeleteModel(ctx context.Context, teamID, id string) error
	// CountAgentsUsingModel returns the number of active agents whose
	// model_name references this model id.
	CountAgentsUsingModel(ctx context.Context, modelID string) (int64, error)
	// ListAgentsUsingModel returns up to 20 active agents referencing the
	// model, for the model_in_use 409 body.
	ListAgentsUsingModel(ctx context.Context, modelID string) ([]AgentRef, error)
}

// IsNotFound reports whether err is ErrModelNotFound (or wraps it). Store
// implementations return ErrModelNotFound on pgx.ErrNoRows.
func IsNotFound(err error) bool { return errors.Is(err, ErrModelNotFound) }
