package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// gcmNonceLen is the standard AES-GCM nonce length (12 bytes). GCM nonces must
// never repeat under the same key; we generate a fresh one per Encrypt via
// crypto/rand.
const gcmNonceLen = 12

// aesKeyLen is the AES-256 key length in bytes (32). NewCipher rejects keys of
// any other length.
const aesKeyLen = 32

// Cipher provides AES-256-GCM authenticated encryption. The same key encrypts
// and decrypts (symmetric). Each Encrypt call generates a new random nonce so
// encrypting the same plaintext twice yields different ciphertexts.
//
// The wire format is base64(nonce || ciphertext || auth_tag). The auth tag is
// appended by GCM's Seal and verified on Open, so any tampering with the
// ciphertext or nonce causes Decrypt to fail.
type Cipher struct {
	aead cipher.AEAD
}

// ErrInvalidKey is returned when the encryption key is not exactly 32 bytes
// (AES-256). Wrap-checked so callers can branch on key-length failures.
var ErrInvalidKey = errors.New("invalid encryption key")

// NewCipher builds a Cipher from a 32-byte AES-256 key. Callers obtain the key
// by base64-decoding config CryptoConfig.EncryptionKey at startup.
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != aesKeyLen {
		return nil, fmt.Errorf("%w: must be %d bytes, got %d", ErrInvalidKey, aesKeyLen, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: create AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: create GCM: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt encrypts plaintext and returns base64(nonce || ciphertext || tag).
// A new 12-byte nonce is drawn from crypto/rand on every call.
func (c *Cipher) Encrypt(plaintext []byte) (string, error) {
	nonce := make([]byte, gcmNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("crypto: read nonce: %w", err)
	}
	// Seal appends ciphertext+tag to dst, reusing nonce as the dst prefix so
	// the output layout is nonce || ciphertext || tag in one allocation.
	out := c.aead.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt reverses Encrypt. It rejects malformed base64, truncated nonces, and
// any tag mismatch (tampered ciphertext) with a non-nil error.
func (c *Cipher) Decrypt(b64Ciphertext string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(b64Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("crypto: decode ciphertext base64: %w", err)
	}
	if len(raw) < gcmNonceLen {
		return nil, fmt.Errorf("crypto: ciphertext too short: got %d bytes", len(raw))
	}
	nonce, ct := raw[:gcmNonceLen], raw[gcmNonceLen:]
	plaintext, err := c.aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("crypto: decrypt: %w", err)
	}
	return plaintext, nil
}

// EncryptString is a byte/string convenience wrapper around Encrypt.
func (c *Cipher) EncryptString(plaintext string) (string, error) {
	return c.Encrypt([]byte(plaintext))
}

// DecryptString is a byte/string convenience wrapper around Decrypt.
func (c *Cipher) DecryptString(b64Ciphertext string) (string, error) {
	b, err := c.Decrypt(b64Ciphertext)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
