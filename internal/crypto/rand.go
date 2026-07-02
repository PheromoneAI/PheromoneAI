// Package crypto provides pheromoneai's cryptographic primitives: AES-256-GCM
// symmetric encryption, HS256 JWT sign/verify, HMAC request signing, bcrypt
// password hashing, and CSPRNG-based random token generation.
//
// All randomness comes from crypto/rand; math/rand is forbidden here because it
// is predictable. Secrets are never logged by this package — callers must
// redact ciphertext and tokens before emitting them (see internal/logging).
package crypto

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
)

// RandomBytes returns n cryptographically-secure random bytes.
func RandomBytes(n int) ([]byte, error) {
	if n <= 0 {
		return nil, fmt.Errorf("crypto: RandomBytes requires n > 0, got %d", n)
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("crypto: read random bytes: %w", err)
	}
	return b, nil
}

// RandomURLSafe returns a URL-safe base64 string encoding n random bytes.
// n=32 → 43 chars (no padding), suitable for opaque bearer tokens.
func RandomURLSafe(n int) (string, error) {
	b, err := RandomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// base62Alphabet (0-9 A-Z a-z). Used for human-readable tokens like agent
// access keys, which may appear in URLs and config without escaping.
const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var base62Big = big.NewInt(62)

// base62Encode encodes b into the base62 alphabet using math/big so there is no
// hand-rolled big-integer division to get wrong. A zero input encodes to "0".
func base62Encode(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	num := new(big.Int).SetBytes(b)
	if num.Sign() == 0 {
		return "0"
	}
	out := make([]byte, 0, len(b)*2)
	rem := new(big.Int)
	for num.Sign() > 0 {
		num.QuoRem(num, base62Big, rem)
		out = append(out, base62Alphabet[rem.Int64()])
	}
	// reverse (least-significant digit was appended first)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

// RandomBase62 returns a base62 string derived from byteLen random bytes.
// Use it for short, human-readable identifiers (agent access keys, ref tokens).
func RandomBase62(byteLen int) (string, error) {
	b, err := RandomBytes(byteLen)
	if err != nil {
		return "", err
	}
	return base62Encode(b), nil
}

// RandomTokenWithPrefix returns "{prefix}-{base62}" from byteLen random bytes.
// Example: RandomTokenWithPrefix("agt", 16) → "agt-3xK9mQ2pN8vR1wYb".
func RandomTokenWithPrefix(prefix string, byteLen int) (string, error) {
	body, err := RandomBase62(byteLen)
	if err != nil {
		return "", err
	}
	return prefix + "-" + body, nil
}
