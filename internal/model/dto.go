package model

import "time"

// CreateModelRequest is the body for POST /api/teams/{tid}/models. provider
// must be a registered provider key; model_name and api_key are required.
type CreateModelRequest struct {
	Name               string   `json:"name"`
	Provider           string   `json:"provider"`
	ModelName          string   `json:"model_name"`
	APIBaseURL         string   `json:"api_base_url"`
	APIKey             string   `json:"api_key"`
	DefaultMaxTokens   *int32   `json:"default_max_tokens"`
	DefaultTemperature *float64 `json:"default_temperature"`
	DefaultTopP        *float64 `json:"default_top_p"`
	RateLimitPerMin    *int32   `json:"rate_limit_per_min"`
	MaxTokensPerDay    *int64   `json:"max_tokens_per_day"`
	Enabled            *bool    `json:"enabled"`
}

// UpdateModelRequest is the body for PATCH /api/teams/{tid}/models/{id}. All
// fields optional; provider is rejected (provider_immutable). A non-empty
// api_key rotates the encrypted key.
type UpdateModelRequest struct {
	Name               *string  `json:"name"`
	APIBaseURL         *string  `json:"api_base_url"`
	APIKey             *string  `json:"api_key"`
	DefaultMaxTokens   *int32   `json:"default_max_tokens"`
	DefaultTemperature *float64 `json:"default_temperature"`
	DefaultTopP        *float64 `json:"default_top_p"`
	RateLimitPerMin    *int32   `json:"rate_limit_per_min"`
	MaxTokensPerDay    *int64   `json:"max_tokens_per_day"`
	Enabled            *bool    `json:"enabled"`
	Provider           *string  `json:"provider"` // rejected if present
}

// ModelResponse is the canonical model representation. It NEVER contains the
// api_key plaintext or the api_key_encrypted ciphertext; api_key_preview is the
// masked form (MaskAPIKey of the decrypted key).
type ModelResponse struct {
	ID                 string    `json:"id"`
	TeamID             string    `json:"team_id"`
	Name               string    `json:"name"`
	Provider           string    `json:"provider"`
	ModelName          string    `json:"model_name"`
	APIBaseURL         string    `json:"api_base_url"`
	APIKeyPreview      string    `json:"api_key_preview"`
	DefaultMaxTokens   int32     `json:"default_max_tokens"`
	DefaultTemperature float64   `json:"default_temperature"`
	DefaultTopP        float64   `json:"default_top_p"`
	RateLimitPerMin    int32     `json:"rate_limit_per_min"`
	MaxTokensPerDay    int64     `json:"max_tokens_per_day"`
	Enabled            bool      `json:"enabled"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// CreateModelResponse is the minimal POST return: id + masked preview (spec:
// POST 返回体可以仅返回 id + api_key_preview).
type CreateModelResponse struct {
	ID            string `json:"id"`
	APIKeyPreview string `json:"api_key_preview"`
}
