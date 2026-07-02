package credentials

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// NoopHook is the zero implementation of agent.CredentialsHook used until the
// real hook is wired (and by tests that don't care about credentials). It
// returns empty values so the publish response carries no secret fields.
type NoopHook struct{}

// OnFirstPublish satisfies agent.CredentialsHook (tx accepted, ignored).
func (NoopHook) OnFirstPublish(context.Context, pgx.Tx, string) (string, string, error) {
	return "", "", nil
}

// Hook is the real agent.CredentialsHook: on first publish it mints the AK/SK
// + default bearer token inside the publish transaction (via Store.IssueFirstPublish)
// and returns the plaintext values for the display_once response. It implements
// agent.CredentialsHook structurally without importing the agent package.
type Hook struct {
	store  Store
	cipher *crypto.Cipher
}

// NewHook builds a credentials Hook backed by the given store + shared cipher.
// The cipher encrypts the secret key (single PHEROMONEAI_CRYPTO_ENCRYPTION_KEY).
func NewHook(store Store, cipher *crypto.Cipher) *Hook {
	return &Hook{store: store, cipher: cipher}
}

// OnFirstPublish satisfies agent.CredentialsHook. It delegates to
// Store.IssueFirstPublish, which is a no-op-return (empty strings) when the
// agent already has an aksk row (i.e. not the first publish). The tx is the
// publish transaction, so the credential rows commit/rollback with the status
// move (spec: OnFirstPublish 事务集成).
func (h *Hook) OnFirstPublish(ctx context.Context, tx pgx.Tx, agentID string) (string, string, error) {
	sk, bearer, err := h.store.IssueFirstPublish(ctx, tx, agentID)
	if err != nil {
		return "", "", fmt.Errorf("credentials: first publish: %w", err)
	}
	return sk, bearer, nil
}
