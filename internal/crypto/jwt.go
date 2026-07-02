package crypto

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SignerConfig carries HS256 JWT signing parameters. crypto does not import
// config (it is a lower layer), so the config layer adapts its JWTConfig into
// this struct at startup.
type SignerConfig struct {
	Secret   []byte
	Issuer   string // iss claim, enforced on parse
	Audience string // aud claim, enforced on parse
}

// ClaimType identifies a token's purpose so a verifier can refuse a token used
// outside its intended domain (e.g. a ref_token presented as an access token).
type ClaimType string

const (
	ClaimAccess   ClaimType = "access"    // B 端用户会话 token
	ClaimService  ClaimType = "service"   // A2A Service Token（pheromoneai 内部签发）
	ClaimRefToken ClaimType = "ref_token" // MCP 异步回调 ref_token
)

// Claims is the pheromoneai JWT claim set. It embeds RegisteredClaims (iss/aud/
// exp/sub/jti) and adds pheromoneai-specific identity fields. The Type field
// discriminates access/service/ref_token so a verifier can scope a token to its
// domain.
type Claims struct {
	jwt.RegisteredClaims
	UserID  string `json:"user_id,omitempty"`
	AgentID string `json:"agent_id,omitempty"` // service token / agent-scoped token
	TeamID  string `json:"team_id,omitempty"`
	Type    string `json:"type,omitempty"`
}

// Signer signs and parses HS256 JWTs. The signing method is pinned to HS256 on
// both sign and parse to reject alg=none and alg-confusion attacks.
type Signer struct {
	secret   []byte
	issuer   string
	audience string
}

// ErrWeakSignerSecret is returned when the signing secret is empty.
var ErrWeakSignerSecret = errors.New("jwt signer secret must be non-empty")

// NewSigner builds a Signer. The secret must be non-empty; callers should pass
// a >=32-char secret from config (config.Validate enforces that).
func NewSigner(cfg SignerConfig) (*Signer, error) {
	if len(cfg.Secret) == 0 {
		return nil, ErrWeakSignerSecret
	}
	return &Signer{
		secret:   cfg.Secret,
		issuer:   cfg.Issuer,
		audience: cfg.Audience,
	}, nil
}

// Sign mints a JWT for the given claims, valid for ttl from now. It forces
// HS256, sets iss/aud/iat/nbf/exp, and returns the compact token string.
func (s *Signer) Sign(claims Claims, ttl time.Duration) (string, error) {
	now := time.Now()
	claims.Issuer = s.issuer
	claims.Audience = []string{s.audience}
	claims.IssuedAt = jwt.NewNumericDate(now)
	claims.NotBefore = jwt.NewNumericDate(now)
	if claims.ExpiresAt == nil {
		claims.ExpiresAt = jwt.NewNumericDate(now.Add(ttl))
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("crypto: sign jwt: %w", err)
	}
	return signed, nil
}

// ErrInvalidToken wraps any JWT parse/validation failure.
var ErrInvalidToken = errors.New("invalid token")

// Parse validates the token's signature (HS256 only), exp, iss, and aud, and
// returns the decoded Claims. Any failure — wrong algorithm, expired token,
// issuer/audience mismatch, bad signature — yields a non-nil error wrapping
// ErrInvalidToken.
func (s *Signer) Parse(tokenStr string) (*Claims, error) {
	claims := &Claims{}
	// Parser enforces exp by default. WithIssuer/WithAudience also pin iss/aud.
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(s.issuer),
		jwt.WithAudience(s.audience),
	)
	token, err := parser.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		// Double-check the method is HS256 inside the keyfunc too; this is the
		// defense against alg=none / alg-confusion even if WithValidMethods were
		// ever loosened.
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("%w: unexpected signing method %v", ErrInvalidToken, t.Header["alg"])
		}
		return s.secret, nil
	})
	if err != nil {
		// Wrap with %w (not %s) so the original error chain — including
		// jwt.ErrTokenExpired — is preserved for callers that classify the cause
		// (e.g. ServiceTokenSigner.Verify distinguishes expired from invalid).
		return nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if !token.Valid {
		return nil, fmt.Errorf("%w: token not valid", ErrInvalidToken)
	}
	return claims, nil
}
