// Package model implements the Team model pool subdomain: API-key encryption,
// the LLMProvider registry, the built-in provider stubs, and the LoadModel
// loader. It owns the request/response DTOs, domain error codes, and the Store
// interface that internal/store/pg implements (interface defined at the
// consumer, per project convention).
//
// API keys are encrypted with the single AES-256-GCM master key already loaded
// by the crypto capability (PHEROMONEAI_CRYPTO_ENCRYPTION_KEY). There is no
// separate MODEL_ENCRYPTION_KEY: bootstrap.OpenCrypto fail-fast validates the
// key at startup (exit 2), so model encryption inherits that contract. The
// EncryptAPIKey/DecryptAPIKey surface stays stable if a future proposal moves
// to envelope encryption or an external KMS.
package model

import (
	"fmt"
	"strings"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// ErrEncryptionFailed is returned by EncryptAPIKey when the AES-GCM seal fails
// (e.g. nonce read error). Mapped to model_encryption_failed (500).
var ErrEncryptionFailed = fmt.Errorf("model: encrypt api key failed")

// ErrDecryptionFailed is returned by DecryptAPIKey when the ciphertext is
// malformed or the auth tag does not verify (wrong key / tampering). Mapped to
// model_decryption_failed (500).
var ErrDecryptionFailed = fmt.Errorf("model: decrypt api key failed")

// KeyManager wraps the process AES-256-GCM cipher for API-key encrypt/decrypt.
// It is held by the handler (encrypt on write) and the loader (decrypt on load).
// Constructed once at startup from bootstrap.OpenCrypto's Cipher.
type KeyManager struct {
	cipher *crypto.Cipher
}

// NewKeyManager builds a KeyManager over the given cipher. cipher must be
// non-nil (admin/gateway/worker all open crypto at startup; tests inject one).
func NewKeyManager(c *crypto.Cipher) *KeyManager {
	return &KeyManager{cipher: c}
}

// EncryptAPIKey seals the plaintext API key with AES-256-GCM and returns
// base64(nonce || ciphertext || tag). The plaintext is not retained after the
// call returns.
func (k *KeyManager) EncryptAPIKey(plain string) (string, error) {
	ct, err := k.cipher.EncryptString(plain)
	if err != nil {
		return "", ErrEncryptionFailed
	}
	return ct, nil
}

// DecryptAPIKey reverses EncryptAPIKey. A malformed or tampered ciphertext
// yields ErrDecryptionFailed; callers must NOT surface the underlying error
// detail to external API clients.
func (k *KeyManager) DecryptAPIKey(b64Ciphertext string) (string, error) {
	plain, err := k.cipher.DecryptString(b64Ciphertext)
	if err != nil {
		return "", ErrDecryptionFailed
	}
	return plain, nil
}

// MaskAPIKey returns a non-reversible preview of an API key: the first 3 and
// last 4 characters separated by an ellipsis ("sk-…ABCD"). Keys ≤ 7 chars are
// fully masked to avoid leaking any plaintext fragment. Used for the
// api_key_preview field in every model API response.
func MaskAPIKey(plain string) string {
	n := len(plain)
	if n <= 7 {
		return strings.Repeat("*", n)
	}
	return plain[:3] + "…" + plain[n-4:]
}
