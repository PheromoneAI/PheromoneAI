package pg

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// Compile-time check that CredentialStore satisfies credentials.Store.
var _ credentials.Store = (*CredentialStore)(nil)

// CredentialStore implements credentials.Store against the agent_api_tokens
// table (bearer rows + aksk rows). The shared *crypto.Cipher encrypts secret
// keys (single PHEROMONEAI_CRYPTO_ENCRYPTION_KEY). IssueFirstPublish binds a
// tx-scoped Queries so the credential rows commit/rollback with the publish
// status move; CRUD methods use the pool-bound Queries.
type CredentialStore struct {
	pool   *pgxpool.Pool
	q      *gen.Queries
	cipher *crypto.Cipher
}

// NewCredentialStore builds a CredentialStore. The cipher is the shared
// AES-256-GCM cipher from bootstrap.OpenCrypto (no separate SK key in v0.1).
func NewCredentialStore(pool *pgxpool.Pool, cipher *crypto.Cipher) *CredentialStore {
	return &CredentialStore{pool: pool, q: gen.New(pool), cipher: cipher}
}

// tokenIDBytes is the CSPRNG length for a token row id (base62 → ~8 chars).
const tokenIDBytes = 8

// IssueFirstPublish mints the AK/SK + default bearer for an agent inside tx.
// When the agent already has an aksk row (not first publish) it returns empty
// strings (the publish response then omits the secret fields). The credential
// rows are written against tx so they commit/rollback with the status move.
func (s *CredentialStore) IssueFirstPublish(ctx context.Context, tx pgx.Tx, agentID string) (string, string, error) {
	q := s.q.WithTx(tx)
	// First-publish check: an existing aksk row means this is a re-publish
	// (disabled→published), not a first publish — skip minting.
	has, err := q.HasAgentAKSK(ctx, agentID)
	if err != nil {
		return "", "", fmt.Errorf("check existing aksk: %w", err)
	}
	if has {
		return "", "", nil
	}

	// AK/SK.
	aksk, err := credentials.GenerateAKSK()
	if err != nil {
		return "", "", err
	}
	skEnc, err := credentials.EncryptSK(s.cipher, aksk.SecretKey)
	if err != nil {
		return "", "", err
	}
	akskID, err := crypto.RandomBase62(tokenIDBytes)
	if err != nil {
		return "", "", err
	}
	akskName := "default"
	if _, err := q.InsertAgentToken(ctx, gen.InsertAgentTokenParams{
		ID:                 "tok-" + akskID,
		AgentID:            agentID,
		TokenType:          credentials.TokenTypeAKSK,
		TokenName:          &akskName,
		Scopes:             jsonBytes([]string{credentials.ScopeRunsCreate, credentials.ScopeRunsRead}),
		AccessKey:          &aksk.AccessKey,
		SecretKeyEncrypted: &skEnc,
	}); err != nil {
		return "", "", fmt.Errorf("insert aksk: %w", err)
	}

	// Default bearer token.
	bearer, err := credentials.GenerateBearerToken()
	if err != nil {
		return "", "", err
	}
	bearerID, err := crypto.RandomBase62(tokenIDBytes)
	if err != nil {
		return "", "", err
	}
	defaultName := credentials.DefaultBearerName
	defaultScopes := jsonBytes([]string{credentials.ScopeRunsCreate, credentials.ScopeRunsRead})
	if _, err := q.InsertAgentToken(ctx, gen.InsertAgentTokenParams{
		ID:          "tok-" + bearerID,
		AgentID:     agentID,
		TokenType:   credentials.TokenTypeBearer,
		TokenName:   &defaultName,
		TokenPrefix: &bearer.TokenPrefix,
		TokenHash:   &bearer.TokenHash,
		// The default bearer is unrestricted; the column is NOT NULL so we store
		// the full run scope set (null scopes = all, represented by the default).
		Scopes: defaultScopes,
	}); err != nil {
		return "", "", fmt.Errorf("insert default bearer: %w", err)
	}

	return aksk.SecretKey, bearer.Token, nil
}

// CreateBearer mints a bearer token, persists hash + prefix, returns plaintext.
func (s *CredentialStore) CreateBearer(ctx context.Context, p credentials.CreateBearerParams) (string, credentials.BearerRow, error) {
	bearer, err := credentials.GenerateBearerToken()
	if err != nil {
		return "", credentials.BearerRow{}, err
	}
	id, err := crypto.RandomBase62(tokenIDBytes)
	if err != nil {
		return "", credentials.BearerRow{}, err
	}
	var namePtr *string
	if p.Name != "" {
		namePtr = &p.Name
	}
	// The scopes column is NOT NULL; nil caller scopes means "all scopes",
	// represented by the full run scope set (DEFAULT is the same set).
	scopes := p.Scopes
	if scopes == nil {
		scopes = []string{credentials.ScopeRunsCreate, credentials.ScopeRunsRead}
	}
	scopesBytes := jsonBytes(scopes)
	var expires pgtype.Timestamptz
	if p.ExpiresAt != nil {
		expires = pgtype.Timestamptz{Time: *p.ExpiresAt, Valid: true}
	}
	row, err := s.q.InsertAgentToken(ctx, gen.InsertAgentTokenParams{
		ID:          "tok-" + id,
		AgentID:     p.AgentID,
		TokenType:   credentials.TokenTypeBearer,
		TokenName:   namePtr,
		TokenPrefix: &bearer.TokenPrefix,
		TokenHash:   &bearer.TokenHash,
		Scopes:      scopesBytes,
		ExpiresAt:   expires,
	})
	if err != nil {
		return "", credentials.BearerRow{}, fmt.Errorf("insert bearer: %w", err)
	}
	return bearer.Token, bearerRowFromGen(row), nil
}

// ListTokens returns all bearer rows + the single aksk row (if any) for an agent.
func (s *CredentialStore) ListTokens(ctx context.Context, agentID string) ([]credentials.BearerRow, *credentials.AKSKRow, error) {
	rows, err := s.q.ListAgentTokens(ctx, agentID)
	if err != nil {
		return nil, nil, fmt.Errorf("list tokens: %w", err)
	}
	var bearers []credentials.BearerRow
	var aksk *credentials.AKSKRow
	for _, r := range rows {
		switch r.TokenType {
		case credentials.TokenTypeBearer:
			bearers = append(bearers, bearerRowFromGen(r))
		case credentials.TokenTypeAKSK:
			a := akskRowFromGen(r)
			aksk = &a
		}
	}
	return bearers, aksk, nil
}

// RevokeToken soft-deletes a bearer token (sets revoked_at = NOW()).
func (s *CredentialStore) RevokeToken(ctx context.Context, agentID, tokenID string) error {
	// Verify the token exists + belongs to the agent + is a bearer (aksk is not
	// revokable here; use reset). GetAgentTokenByID is scoped by agent_id.
	row, err := s.q.GetAgentTokenByID(ctx, gen.GetAgentTokenByIDParams{ID: tokenID, AgentID: agentID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return credentials.ErrTokenNotFound
		}
		return fmt.Errorf("get token: %w", err)
	}
	if row.TokenType != credentials.TokenTypeBearer {
		return credentials.ErrTokenNotFound
	}
	if row.RevokedAt.Valid {
		return nil // idempotent: already revoked
	}
	return s.q.RevokeAgentToken(ctx, gen.RevokeAgentTokenParams{ID: tokenID, AgentID: agentID})
}

// GetAKSK returns the agent's current AK/SK row.
func (s *CredentialStore) GetAKSK(ctx context.Context, agentID string) (credentials.AKSKRow, error) {
	row, err := s.q.GetAgentAKSK(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return credentials.AKSKRow{}, credentials.ErrAKSKNotFound
		}
		return credentials.AKSKRow{}, fmt.Errorf("get aksk: %w", err)
	}
	return akskRowFromGen(row), nil
}

// ResetAKSK overwrites the agent's AK/SK with a fresh pair, returns the new SK.
func (s *CredentialStore) ResetAKSK(ctx context.Context, agentID string) (string, string, error) {
	row, err := s.q.GetAgentAKSK(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", credentials.ErrAKSKNotFound
		}
		return "", "", fmt.Errorf("get aksk for reset: %w", err)
	}
	aksk, err := credentials.GenerateAKSK()
	if err != nil {
		return "", "", err
	}
	skEnc, err := credentials.EncryptSK(s.cipher, aksk.SecretKey)
	if err != nil {
		return "", "", err
	}
	if err := s.q.ResetAgentAKSK(ctx, gen.ResetAgentAKSKParams{
		ID:                 row.ID,
		AgentID:            agentID,
		AccessKey:          &aksk.AccessKey,
		SecretKeyEncrypted: &skEnc,
	}); err != nil {
		return "", "", fmt.Errorf("reset aksk: %w", err)
	}
	return aksk.SecretKey, aksk.AccessKey, nil
}

// GetBearerByHash looks up an active bearer by SHA-256 hash (Authenticator).
func (s *CredentialStore) GetBearerByHash(ctx context.Context, tokenHash string) (credentials.BearerRow, error) {
	row, err := s.q.GetBearerByHash(ctx, &tokenHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return credentials.BearerRow{}, credentials.ErrBearerNotFound
		}
		return credentials.BearerRow{}, fmt.Errorf("get bearer by hash: %w", err)
	}
	return bearerRowFromGen(row), nil
}

// GetAKSKByAccessKey looks up the AK/SK row for an access key (HMAC path).
func (s *CredentialStore) GetAKSKByAccessKey(ctx context.Context, accessKey string) (credentials.AKSKRow, error) {
	row, err := s.q.GetAKSKByAccessKey(ctx, &accessKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return credentials.AKSKRow{}, credentials.ErrAKSKNotFound
		}
		return credentials.AKSKRow{}, fmt.Errorf("get aksk by access key: %w", err)
	}
	return akskRowFromGen(row), nil
}

// GetAgentStatus returns the agent's status + soft-delete flag (agent_disabled).
func (s *CredentialStore) GetAgentStatus(ctx context.Context, agentID string) (string, bool, error) {
	row, err := s.q.GetAgentStatusByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, credentials.ErrAgentNotFound
		}
		return "", false, fmt.Errorf("get agent status: %w", err)
	}
	return row.Status, row.DeletedAt.Valid, nil
}

// BatchUpdateLastUsedAt bulk-bumps last_used_at for the given bearer ids.
func (s *CredentialStore) BatchUpdateLastUsedAt(ctx context.Context, tokenIDs []string) error {
	if len(tokenIDs) == 0 {
		return nil
	}
	return s.q.BatchUpdateTokenLastUsedAt(ctx, tokenIDs)
}

// --- row mappers ---------------------------------------------------------

// bearerRowFromGen maps a gen.AgentApiToken (bearer) to the domain BearerRow.
func bearerRowFromGen(r gen.AgentApiToken) credentials.BearerRow {
	row := credentials.BearerRow{
		ID:        r.ID,
		AgentID:   r.AgentID,
		Scopes:    sliceStringFromJSON(r.Scopes),
		CreatedAt: r.CreatedAt.Time,
	}
	if r.TokenName != nil {
		row.Name = *r.TokenName
	}
	if r.TokenPrefix != nil {
		row.TokenPrefix = *r.TokenPrefix
	}
	if r.LastUsedAt.Valid {
		t := r.LastUsedAt.Time
		row.LastUsedAt = &t
	}
	if r.ExpiresAt.Valid {
		t := r.ExpiresAt.Time
		row.ExpiresAt = &t
	}
	if r.RevokedAt.Valid {
		t := r.RevokedAt.Time
		row.RevokedAt = &t
	}
	return row
}

// akskRowFromGen maps a gen.AgentApiToken (aksk) to the domain AKSKRow.
func akskRowFromGen(r gen.AgentApiToken) credentials.AKSKRow {
	row := credentials.AKSKRow{
		ID:        r.ID,
		AgentID:   r.AgentID,
		CreatedAt: r.CreatedAt.Time,
	}
	if r.AccessKey != nil {
		row.AccessKey = *r.AccessKey
	}
	if r.SecretKeyEncrypted != nil {
		row.SecretKeyEncrypted = *r.SecretKeyEncrypted
	}
	if r.LastUsedAt.Valid {
		t := r.LastUsedAt.Time
		row.LastUsedAt = &t
	}
	if r.RevokedAt.Valid {
		t := r.RevokedAt.Time
		row.RevokedAt = &t
	}
	return row
}
