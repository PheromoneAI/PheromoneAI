// Package credentials implements the Agent external-authentication credential
// subdomain: Bearer Token and AK/SK (HMAC) generation, encryption, the
// first-publish hook, and the gateway-side Authenticator middleware
// (Bearer-preferred / HMAC-fallback).
//
// Storage lives in agent_api_tokens (one row per credential): bearer rows hold
// a SHA-256 token_hash + token_prefix; aksk rows hold a plaintext access_key +
// AES-256-GCM-encrypted secret_key_encrypted. Plaintext secrets are returned to
// the caller exactly once (display_once) and never persisted.
//
// Encryption reuses the single PHEROMONEAI_CRYPTO_ENCRYPTION_KEY via the shared
// *crypto.Cipher (no separate AGENT_SK_ENCRYPTION_KEY in v0.1, per the
// crypto-and-jwt decision).
package credentials

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// bearerPrefix marks an agent bearer token. Chosen so a leaked token is
// identifiable as an pheromoneai credential and so Authorization parsers can
// cheaply reject non-agent tokens.
const bearerPrefix = "agt"

// bearerBodyBytes is the CSPRNG byte length fed to base62 for the token body.
// 32 bytes → ~43 base62 chars → "agt-" + body ≈ 47 chars (design: token 字符集
// 与长度). The body carries 256 bits of entropy, far beyond brute-force reach.
const bearerBodyBytes = 32

// GeneratedBearer is the result of GenerateBearerToken. Token is the plaintext
// shown once; TokenHash (SHA-256 hex) and TokenPrefix are persisted for
// lookup + display.
type GeneratedBearer struct {
	Token       string // "agt-{base62}", plaintext (display_once only)
	TokenHash   string // SHA-256(Token) hex, 64 chars, persisted
	TokenPrefix string // first 8 chars of Token, persisted for UI display
}

// GenerateBearerToken mints a fresh bearer token: 32 random bytes → base62 →
// "agt-{body}", plus its SHA-256 hash and 8-char prefix. The plaintext Token
// is returned to the caller for one-time display; only TokenHash and
// TokenPrefix are persisted (spec: Bearer Token 生成与存储).
func GenerateBearerToken() (*GeneratedBearer, error) {
	token, err := crypto.RandomTokenWithPrefix(bearerPrefix, bearerBodyBytes)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(token))
	return &GeneratedBearer{
		Token:       token,
		TokenHash:   hex.EncodeToString(sum[:]),
		TokenPrefix: token[:8],
	}, nil
}
