// Package callback implements the async-MCP-callback subdomain: the ref_token
// JWT (Worker signs, Gateway verifies) and the external_event SystemMessage
// the Gateway injects as an inject run's input.
//
// ref_token is a stateless HS256 JWT binding a single (thread_id, run_id,
// tool_call_id, mcp_server, tool_name) tuple. The Gateway verifies it without
// any DB/Redis lookup (design: < 1ms, horizontally scalable). It shares the
// HS256 secret + iss/aud with the access-token Signer (crypto.SignerConfig from
// the same JWT_SECRET), but uses its own claims struct — crypto.Signer.Parse is
// hardcoded to *crypto.Claims, which lacks the ref_token binding fields.
package callback

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// RefTokenTTL is the default ref_token lifetime (design: 24h covers 99% of
// long-task audit scenarios; > 24h tasks rely on the MCP server re-notifying).
const RefTokenTTL = 24 * time.Hour

// RefClaims is the ref_token claim set. It embeds RegisteredClaims (iss/aud/exp
// /iat/jti) and adds the MCP-async-callback binding fields. Type is pinned to
// crypto.ClaimRefToken so a verifier can refuse a token minted for a different
// domain (e.g. an access token presented as a ref_token).
type RefClaims struct {
	jwt.RegisteredClaims
	Type       string `json:"type,omitempty"`
	ThreadID   string `json:"thread_id"`
	RunID      string `json:"run_id"`
	ToolCallID string `json:"tool_call_id"`
	MCPServer  string `json:"mcp_server"`
	ToolName   string `json:"tool_name"`
}

// ErrRefTokenExpired is returned by Parse when the token's exp has passed. It
// is wrapped inside crypto.ErrInvalidToken so callers that only care about
// "valid or not" can keep using errors.Is(err, crypto.ErrInvalidToken), while
// the callback handler distinguishes expired (401 ref_token_expired) from
// otherwise-invalid (401 ref_token_invalid) via errors.Is(err, ErrRefTokenExpired).
var ErrRefTokenExpired = errors.New("ref_token expired")

// RefTokenSigner signs and parses ref_token JWTs. It mirrors crypto.Signer
// (HS256 pinned on both sign and parse, iss/aud enforced) but operates on
// RefClaims. The secret/iss/aud come from the same crypto.SignerConfig the
// access-token Signer uses (single JWT_SECRET shared by admin/gateway/worker).
type RefTokenSigner struct {
	secret   []byte
	issuer   string
	audience string
}

// NewRefTokenSigner builds a RefTokenSigner from the shared JWT signing config.
// The secret must be non-empty (config.Validate enforces >= 32 chars at
// startup); an empty secret yields a signer that fails every Sign/Parse.
func NewRefTokenSigner(cfg crypto.SignerConfig) *RefTokenSigner {
	return &RefTokenSigner{
		secret:   cfg.Secret,
		issuer:   cfg.Issuer,
		audience: cfg.Audience,
	}
}

// Sign mints a ref_token for the given claims, valid for ttl from now. It
// forces HS256, sets iss/aud/iat/nbf/exp, pins Type=ClaimRefToken, and returns
// the compact token string. A zero ttl yields a token that is already expired
// (useful for tests).
func (s *RefTokenSigner) Sign(c RefClaims, ttl time.Duration) (string, error) {
	if len(s.secret) == 0 {
		return "", crypto.ErrWeakSignerSecret
	}
	now := time.Now()
	c.Issuer = s.issuer
	c.Audience = []string{s.audience}
	c.IssuedAt = jwt.NewNumericDate(now)
	c.NotBefore = jwt.NewNumericDate(now)
	if c.ExpiresAt == nil {
		c.ExpiresAt = jwt.NewNumericDate(now.Add(ttl))
	}
	c.Type = string(crypto.ClaimRefToken)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	signed, err := token.SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("callback: sign ref_token: %w", err)
	}
	return signed, nil
}

// Parse validates the ref_token's signature (HS256 only), exp, iss, aud, and
// Type, then returns the decoded RefClaims. Any failure — wrong algorithm,
// expired token, issuer/audience mismatch, wrong Type, bad signature — yields a
// non-nil error. Expired tokens additionally wrap ErrRefTokenExpired (which is
// itself wrapped in crypto.ErrInvalidToken) so callers can classify the cause.
func (s *RefTokenSigner) Parse(tokenStr string) (*RefClaims, error) {
	if len(s.secret) == 0 {
		return nil, crypto.ErrWeakSignerSecret
	}
	claims := &RefClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(s.issuer),
		jwt.WithAudience(s.audience),
	)
	token, err := parser.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		// Double-check the method is HS256 inside the keyfunc too; this is the
		// defense against alg=none / alg-confusion even if WithValidMethods were
		// ever loosened (mirrors crypto.Signer.Parse).
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("%w: unexpected signing method %v", crypto.ErrInvalidToken, t.Header["alg"])
		}
		return s.secret, nil
	})
	if err != nil {
		// jwt.ErrTokenExpired is a sentinel in the error chain only when the
		// parser returns it directly; re-wrap so callers can errors.Is it.
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, fmt.Errorf("%w: %w: %s", crypto.ErrInvalidToken, ErrRefTokenExpired, err.Error())
		}
		return nil, fmt.Errorf("%w: %s", crypto.ErrInvalidToken, err.Error())
	}
	if !token.Valid {
		return nil, fmt.Errorf("%w: token not valid", crypto.ErrInvalidToken)
	}
	// Refuse a token minted for a different domain (defense in depth: an access
	// or service token must not be accepted as a ref_token even if it shared the
	// secret — which it does, by design — because its claims lack the binding
	// fields the callback handler reads).
	if claims.Type != string(crypto.ClaimRefToken) {
		return nil, fmt.Errorf("%w: wrong token type %q", crypto.ErrInvalidToken, claims.Type)
	}
	return claims, nil
}
