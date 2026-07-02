// Package a2a implements the Agent-to-Agent protocol subdomain: Agent Card
// generation, the discover_agents / a2a_call tools the Worker injects into
// every Agent, the Service Token that lets a Worker call another Agent via the
// Gateway, and the A2A HTTP endpoints the Gateway serves.
//
// Service Token is a short-lived (1h) HS256 JWT the Worker mints when it starts
// an Agent run, carrying the caller agent_id + team_id. The Worker's a2a_call
// tool presents it to the Gateway as X-Service-Token; the Gateway verifies it
// (shared JWT_SECRET) and writes caller_agent_id / caller_team_id into the
// request context. It reuses the access-token crypto.Signer (HS256 + iss/aud)
// rather than a bespoke signer because crypto.Claims already carries AgentID /
// TeamID / Type — unlike ref_token, no extra binding fields are needed. The
// Type claim is pinned to crypto.ClaimService so a verifier refuses an access
// or ref_token presented here (defense in depth, same pattern as RefTokenSigner).
package a2a

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// ServiceTokenTTL is the default service-token lifetime (design: 1h covers a
// run's lifespan + headroom; the token is not revocable, TTL is the backstop).
const ServiceTokenTTL = time.Hour

// ErrServiceTokenExpired is returned by Verify when the token's exp has passed.
// It is wrapped inside crypto.ErrInvalidToken so callers that only care about
// "valid or not" keep using errors.Is(err, crypto.ErrInvalidToken), while the
// Gateway distinguishes expired (401 service_token_expired) from otherwise-
// invalid (401 service_token_invalid) via errors.Is(err, ErrServiceTokenExpired).
var ErrServiceTokenExpired = errors.New("service token expired")

// ServiceTokenSigner signs and verifies A2A Service Tokens. It wraps the shared
// crypto.Signer (HS256 pinned on both sign and parse, iss/aud enforced) and
// pins the Type claim to crypto.ClaimService. The secret/iss/aud come from the
// same crypto.SignerConfig the access-token Signer uses (single JWT_SECRET
// shared by admin/gateway/worker), so a token the Worker signs verifies at the
// Gateway.
type ServiceTokenSigner struct {
	signer *crypto.Signer
}

// NewServiceTokenSigner builds a ServiceTokenSigner from the shared JWT signing
// config. The secret must be non-empty (config.Validate enforces >= 32 chars at
// startup).
func NewServiceTokenSigner(cfg crypto.SignerConfig) (*ServiceTokenSigner, error) {
	s, err := crypto.NewSigner(cfg)
	if err != nil {
		return nil, err
	}
	return &ServiceTokenSigner{signer: s}, nil
}

// Sign mints a service token for (agentID, teamID), valid for ttl from now. It
// forces HS256, sets iss/aud/iat/nbf/exp, pins Type=ClaimService, and returns
// the compact token string. A zero ttl yields a token that is already expired
// (useful for tests, mirroring RefTokenSigner.Sign).
func (s *ServiceTokenSigner) Sign(agentID, teamID string, ttl time.Duration) (string, error) {
	return s.signer.Sign(crypto.Claims{
		AgentID: agentID,
		TeamID:  teamID,
		Type:    string(crypto.ClaimService),
	}, ttl)
}

// Verify validates the token's signature (HS256 only), exp, iss, aud, and Type
// (must be ClaimService), then returns the decoded Claims. Any failure yields a
// non-nil error wrapping crypto.ErrInvalidToken. Expired tokens additionally
// wrap ErrServiceTokenExpired so the Gateway can classify the 401 cause.
func (s *ServiceTokenSigner) Verify(tokenStr string) (*crypto.Claims, error) {
	claims, err := s.signer.Parse(tokenStr)
	if err != nil {
		// crypto.Signer.Parse wraps jwt.ErrTokenExpired inside crypto.ErrInvalidToken
		// but does not expose a distinct sentinel; re-detect via errors.Is on the
		// chain so callers can distinguish expired from otherwise-invalid.
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, fmt.Errorf("%w: %w: %s", crypto.ErrInvalidToken, ErrServiceTokenExpired, err.Error())
		}
		return nil, err
	}
	if claims.Type != string(crypto.ClaimService) {
		// Refuse a token minted for a different domain (access/ref_token) even
		// though it shares the secret — its claims are not a service-token
		// identity. Same defense-in-depth as RefTokenSigner.Parse.
		return nil, fmt.Errorf("%w: wrong token type %q", crypto.ErrInvalidToken, claims.Type)
	}
	return claims, nil
}

// VerifyToken is the middleware-friendly adapter: it Verify's the token and
// returns just the caller agent_id + team_id (the only fields the A2A
// middleware needs). The error is the same Verify returns (so
// ServiceTokenHTTPError can still classify expired vs invalid).
func (s *ServiceTokenSigner) VerifyToken(tokenStr string) (agentID, teamID string, err error) {
	claims, err := s.Verify(tokenStr)
	if err != nil {
		return "", "", err
	}
	return claims.AgentID, claims.TeamID, nil
}
