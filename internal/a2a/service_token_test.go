package a2a

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

func testSigner(t *testing.T) *ServiceTokenSigner {
	t.Helper()
	s, err := NewServiceTokenSigner(crypto.SignerConfig{
		Secret:   []byte("test-secret-at-least-32-characters-long-xxxx"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai",
	})
	if err != nil {
		t.Fatalf("NewServiceTokenSigner: %v", err)
	}
	return s
}

func TestServiceToken_SignVerify(t *testing.T) {
	s := testSigner(t)
	tok, err := s.Sign("agent-A", "team-1", time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if tok == "" {
		t.Fatal("empty token")
	}
	claims, err := s.Verify(tok)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.AgentID != "agent-A" {
		t.Errorf("AgentID = %q, want agent-A", claims.AgentID)
	}
	if claims.TeamID != "team-1" {
		t.Errorf("TeamID = %q, want team-1", claims.TeamID)
	}
	if claims.Type != string(crypto.ClaimService) {
		t.Errorf("Type = %q, want %q", claims.Type, crypto.ClaimService)
	}
	if claims.ExpiresAt == nil || claims.ExpiresAt.Before(time.Now()) {
		t.Error("ExpiresAt missing or already past")
	}
}

func TestServiceToken_Expired(t *testing.T) {
	s := testSigner(t)
	// zero ttl → already expired (mirrors RefTokenSigner.Sign contract)
	tok, err := s.Sign("agent-A", "team-1", 0)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	_, err = s.Verify(tok)
	if !errors.Is(err, ErrServiceTokenExpired) {
		t.Errorf("Verify expired: err = %v, want ErrServiceTokenExpired", err)
	}
	// expired also wraps crypto.ErrInvalidToken so generic callers keep working
	if !errors.Is(err, crypto.ErrInvalidToken) {
		t.Errorf("Verify expired: err = %v, want wrap crypto.ErrInvalidToken", err)
	}
}

func TestServiceToken_WrongType(t *testing.T) {
	s := testSigner(t)
	// Mint an access token (Type=access) with the same secret; it must NOT be
	// accepted as a service token (defense in depth — cross-domain refusal).
	tok, err := s.signer.Sign(crypto.Claims{
		AgentID: "agent-A",
		TeamID:  "team-1",
		Type:    string(crypto.ClaimAccess),
	}, time.Hour)
	if err != nil {
		t.Fatalf("Sign access: %v", err)
	}
	_, err = s.Verify(tok)
	if err == nil {
		t.Fatal("Verify accepted access token as service token")
	}
	if errors.Is(err, ErrServiceTokenExpired) {
		t.Errorf("wrong-type classified as expired: %v", err)
	}
	if !errors.Is(err, crypto.ErrInvalidToken) {
		t.Errorf("wrong-type err = %v, want wrap crypto.ErrInvalidToken", err)
	}
}

func TestServiceToken_Tampered(t *testing.T) {
	s := testSigner(t)
	tok, err := s.Sign("agent-A", "team-1", time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	// Flip two characters in the signature segment (last JWT segment) so the
	// HMAC verification reliably fails regardless of base64url edge cases.
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3", len(parts))
	}
	sig := parts[2]
	if len(sig) < 2 {
		t.Fatal("signature too short to tamper")
	}
	flip := func(c byte) byte {
		if c == 'A' {
			return 'B'
		}
		return 'A'
	}
	tamperedSig := string(flip(sig[0])) + string(flip(sig[1])) + sig[2:]
	tampered := parts[0] + "." + parts[1] + "." + tamperedSig
	_, err = s.Verify(tampered)
	if err == nil {
		t.Fatal("Verify accepted tampered token")
	}
	if !errors.Is(err, crypto.ErrInvalidToken) {
		t.Errorf("tampered err = %v, want wrap crypto.ErrInvalidToken", err)
	}
}

func TestServiceToken_EmptySecret(t *testing.T) {
	// NewServiceTokenSigner rejects an empty secret (fail fast at startup).
	_, err := NewServiceTokenSigner(crypto.SignerConfig{Secret: nil, Issuer: "x", Audience: "x"})
	if !errors.Is(err, crypto.ErrWeakSignerSecret) {
		t.Errorf("empty secret err = %v, want ErrWeakSignerSecret", err)
	}
}

func TestServiceToken_SecretNotLeaked(t *testing.T) {
	s := testSigner(t)
	tok, err := s.Sign("agent-A", "team-1", time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if strings.Contains(tok, "test-secret-at-least-32-characters-long-xxxx") {
		t.Error("token string leaked the secret")
	}
	// Ensure jwt package import is used (compile guard for the alias).
	_ = jwt.SigningMethodHS256
}
