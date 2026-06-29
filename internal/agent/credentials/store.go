package credentials

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Bearer token scope constants. v0.1 bearer tokens grant the full run set;
// scopes are stored for forward-compat (future per-token restriction). null
// scopes = all scopes (the default token minted on first publish).
const (
	ScopeRunsCreate = "runs:create"
	ScopeRunsRead   = "runs:read"
)

// TokenType enumerates the agent_api_tokens.token_type values.
const (
	TokenTypeBearer = "bearer"
	TokenTypeAKSK   = "aksk"
)

// DefaultBearerName is the name of the bearer token minted on first publish.
const DefaultBearerName = "default"

// BearerRow is a bearer credential's persisted view (no plaintext token).
type BearerRow struct {
	ID          string
	AgentID     string
	Name        string // "" when NULL
	TokenPrefix string // "" when NULL
	Scopes      []string
	CreatedAt   time.Time
	LastUsedAt  *time.Time // nil when never used
	ExpiresAt   *time.Time // nil = never expires
	RevokedAt   *time.Time // nil = active
}

// AKSKRow is an AK/SK credential's persisted view. SecretKeyEncrypted is the
// AES-256-GCM ciphertext; AccessKey is plaintext (lookups need it).
type AKSKRow struct {
	ID                 string
	AgentID            string
	AccessKey          string
	SecretKeyEncrypted string
	CreatedAt          time.Time
	LastUsedAt         *time.Time
	RevokedAt          *time.Time
}

// CreateBearerParams carries the fields for minting a bearer token. Scopes is
// nil for "all scopes" (stored as NULL); a non-nil slice is stored as JSONB.
// ExpiresAt is nil for a non-expiring token.
type CreateBearerParams struct {
	AgentID   string
	Name      string
	Scopes    []string // nil = all scopes (NULL)
	ExpiresAt *time.Time
}

// Store is the persistence interface for the credentials subdomain, defined
// here at the consumer and implemented by internal/store/pg. Writes that must
// commit atomically with the publish status move (IssueFirstPublish) take a tx;
// CRUD methods manage their own statements.
type Store interface {
	// IssueFirstPublish mints the AK/SK + default bearer token for an agent
	// inside the given tx (so they commit/rollback with the publish status
	// move). It is a no-op-return when the agent already has an aksk row (not
	// first publish). Returns the plaintext secret_key + bearer token for the
	// display_once response.
	IssueFirstPublish(ctx context.Context, tx pgx.Tx, agentID string) (secretKey, bearerToken string, err error)

	// CreateBearer mints a bearer token, persists its hash + prefix, and returns
	// the plaintext token (display_once) + the masked row.
	CreateBearer(ctx context.Context, p CreateBearerParams) (plaintext string, row BearerRow, err error)

	// ListTokens returns all credentials for an agent (bearer + aksk), masked.
	ListTokens(ctx context.Context, agentID string) (bearers []BearerRow, aksk *AKSKRow, err error)

	// RevokeToken soft-deletes a bearer token by id + agent_id.
	RevokeToken(ctx context.Context, agentID, tokenID string) error

	// GetAKSK returns the agent's current AK/SK row, or ErrAKSKNotFound.
	GetAKSK(ctx context.Context, agentID string) (AKSKRow, error)

	// ResetAKSK overwrites the agent's AK/SK with a fresh pair and returns the
	// new plaintext secret_key (display_once).
	ResetAKSK(ctx context.Context, agentID string) (newSecretKey string, newAccessKey string, err error)

	// GetBearerByHash looks up an active (non-revoked, non-expired) bearer by
	// SHA-256 hash. Used by the Authenticator. Returns ErrBearerNotFound on miss.
	GetBearerByHash(ctx context.Context, tokenHash string) (BearerRow, error)

	// GetAKSKByAccessKey looks up the AK/SK row for an access key (HMAC path).
	// Returns ErrAKSKNotFound on miss.
	GetAKSKByAccessKey(ctx context.Context, accessKey string) (AKSKRow, error)

	// GetAgentStatus returns the agent's lifecycle status + soft-delete flag for
	// the agent_disabled check. Returns ErrAgentNotFound on miss.
	GetAgentStatus(ctx context.Context, agentID string) (status string, deleted bool, err error)

	// BatchUpdateLastUsedAt bulk-bumps last_used_at for the given bearer token
	// ids (async flush path).
	BatchUpdateLastUsedAt(ctx context.Context, tokenIDs []string) error
}
