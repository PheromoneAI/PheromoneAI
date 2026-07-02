package credentials

import (
	"encoding/hex"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// accessKeyPrefix marks an agent access key.
const accessKeyPrefix = "AK"

// accessKeyBytes is the CSPRNG byte length for the access key body. 8 bytes →
// 16 hex chars → "AK-" + body = 19 chars (design: AK 字符集与长度). 64 bits is
// enough for a lookup key that is never a secret (the SK carries the entropy).
const accessKeyBytes = 8

// secretKeyBytes is the CSPRNG byte length for the secret key, base62-encoded.
// 32 bytes → ~43 base62 chars (design: SK 长度), 256 bits of entropy.
const secretKeyBytes = 32

// GeneratedAKSK is the result of GenerateAKSK. Both fields are plaintext and
// returned for one-time display; the store persists AccessKey in plaintext
// (lookups) and SecretKey only after EncryptSK.
type GeneratedAKSK struct {
	AccessKey string // "AK-{16 hex}", 19 chars, plaintext (persisted for lookup)
	SecretKey string // base62 of 32 random bytes, plaintext (encrypted before persist)
}

// GenerateAKSK mints a fresh AK/SK pair. The access key is "AK-{8-byte hex}"
// (19 chars); the secret key is base62 of 32 random bytes. The secret key is
// the HMAC signing key, so it carries the credential's entropy (spec: AK/SK
// 生成与加密存储).
func GenerateAKSK() (*GeneratedAKSK, error) {
	akBytes, err := crypto.RandomBytes(accessKeyBytes)
	if err != nil {
		return nil, fmt.Errorf("credentials: generate access key: %w", err)
	}
	sk, err := crypto.RandomBase62(secretKeyBytes)
	if err != nil {
		return nil, fmt.Errorf("credentials: generate secret key: %w", err)
	}
	return &GeneratedAKSK{
		AccessKey: accessKeyPrefix + "-" + hex.EncodeToString(akBytes),
		SecretKey: sk,
	}, nil
}

// EncryptSK encrypts a plaintext secret key with the shared AES-256-GCM cipher
// and returns base64(nonce || ciphertext || tag). The same *crypto.Cipher is
// shared with model API-key encryption (single PHEROMONEAI_CRYPTO_ENCRYPTION_KEY).
func EncryptSK(c *crypto.Cipher, plain string) (string, error) {
	ct, err := c.EncryptString(plain)
	if err != nil {
		return "", fmt.Errorf("credentials: encrypt secret key: %w", err)
	}
	return ct, nil
}

// DecryptSK reverses EncryptSK. A wrong key or tampered ciphertext yields an
// error; callers must not surface the underlying detail to external clients.
func DecryptSK(c *crypto.Cipher, b64Ciphertext string) (string, error) {
	plain, err := c.DecryptString(b64Ciphertext)
	if err != nil {
		return "", fmt.Errorf("credentials: decrypt secret key: %w", err)
	}
	return plain, nil
}

// SignHMAC computes the request signature for an AK/SK credential, matching the
// contract implemented by crypto.SignRequest: HMAC-SHA256(SK, body || timestamp
// || nonce), base64-encoded. External integrators sign the same way; the
// Authenticator re-derives and compares in constant time.
func SignHMAC(secretKey string, body []byte, timestamp, nonce string) string {
	return crypto.SignRequest(secretKey, body, timestamp, nonce)
}

// verifyHMAC is the internal counterpart to SignHMAC, used by the Authenticator.
// It returns nil on a match (and an in-skew timestamp) and a non-nil error
// otherwise. nonce replay protection is the caller's responsibility (Redis).
func verifyHMAC(secretKey string, body []byte, timestamp, nonce, signature string) error {
	return crypto.VerifyRequest(secretKey, body, timestamp, nonce, signature)
}
