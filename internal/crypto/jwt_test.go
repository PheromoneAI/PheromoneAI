package crypto

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testSigner(t *testing.T) *Signer {
	t.Helper()
	s, err := NewSigner(SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s
}

// Scenario: sign-parse 往返，claims 保留。
func TestSigner_SignParseRoundTrip(t *testing.T) {
	s := testSigner(t)
	in := Claims{
		UserID: "u-123",
		TeamID: "t-456",
		Type:   string(ClaimAccess),
	}
	tok, err := s.Sign(in, time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	out, err := s.Parse(tok)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if out.UserID != "u-123" {
		t.Errorf("user_id = %q, want u-123", out.UserID)
	}
	if out.TeamID != "t-456" {
		t.Errorf("team_id = %q, want t-456", out.TeamID)
	}
	if out.Type != "access" {
		t.Errorf("type = %q, want access", out.Type)
	}
	if out.Issuer != "pheromoneai" {
		t.Errorf("iss = %q, want pheromoneai", out.Issuer)
	}
	if len(out.Audience) != 1 || out.Audience[0] != "pheromoneai-web" {
		t.Errorf("aud = %v, want [pheromoneai-web]", out.Audience)
	}
}

// Scenario: exp 过期 → 失败。
func TestSigner_ExpiredTokenFails(t *testing.T) {
	s := testSigner(t)
	tok, err := s.Sign(Claims{UserID: "u"}, -time.Minute) // already expired
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	_, err = s.Parse(tok)
	if err == nil {
		t.Fatal("expired token should fail to parse")
	}
	if !errors.Is(err, ErrInvalidToken) {
		t.Errorf("error should wrap ErrInvalidToken, got: %v", err)
	}
}

// Scenario: alg=none 攻击 → 失败（强制 HS256）。
func TestSigner_RejectsAlgNone(t *testing.T) {
	// Forge a token with alg=none and empty signature.
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:   "pheromoneai",
			Audience: []string{"pheromoneai-web"},
		},
		UserID: "u",
	}
	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	tok, err := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("forge alg=none token: %v", err)
	}
	s := testSigner(t)
	if _, err := s.Parse(tok); err == nil {
		t.Fatal("alg=none token must be rejected")
	} else if !errors.Is(err, ErrInvalidToken) {
		t.Errorf("error should wrap ErrInvalidToken, got: %v", err)
	}
}

// Scenario: 用不同 secret 签发的 token → 验签失败。
func TestSigner_WrongSecretFails(t *testing.T) {
	s1 := testSigner(t)
	tok, _ := s1.Sign(Claims{UserID: "u"}, time.Hour)

	s2, err := NewSigner(SignerConfig{
		Secret:   []byte("99999999999999999999999999999999"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
	if err != nil {
		t.Fatalf("NewSigner s2: %v", err)
	}
	if _, err := s2.Parse(tok); err == nil {
		t.Fatal("token signed with a different secret must fail")
	}
}

// Scenario: iss 不匹配 → 失败。
func TestSigner_WrongIssuerFails(t *testing.T) {
	s := testSigner(t)
	tok, _ := s.Sign(Claims{UserID: "u"}, time.Hour)

	other, _ := NewSigner(SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "someone-else",
		Audience: "pheromoneai-web",
	})
	if _, err := other.Parse(tok); err == nil {
		t.Fatal("token with mismatched issuer must fail")
	}
}

// Scenario: aud 不匹配 → 失败。
func TestSigner_WrongAudienceFails(t *testing.T) {
	s := testSigner(t)
	tok, _ := s.Sign(Claims{UserID: "u"}, time.Hour)

	other, _ := NewSigner(SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "someone-else",
	})
	if _, err := other.Parse(tok); err == nil {
		t.Fatal("token with mismatched audience must fail")
	}
}

// Scenario: 空 secret → ErrWeakSignerSecret。
func TestNewSigner_RejectsEmptySecret(t *testing.T) {
	if _, err := NewSigner(SignerConfig{}); !errors.Is(err, ErrWeakSignerSecret) {
		t.Errorf("empty secret should return ErrWeakSignerSecret, got: %v", err)
	}
}

// Scenario: 篡改 token 字节 → 失败。
func TestSigner_TamperedTokenFails(t *testing.T) {
	s := testSigner(t)
	tok, _ := s.Sign(Claims{UserID: "u"}, time.Hour)
	// flip a char near the end
	tampered := tok[:len(tok)-2] + "AA"
	if _, err := s.Parse(tampered); err == nil {
		t.Fatal("tampered token must fail")
	}
}

// Scenario: 错误消息明确，且不泄露 secret。
func TestSigner_ErrorDoesNotLeakSecret(t *testing.T) {
	s := testSigner(t)
	_, err := s.Parse("garbage")
	if err == nil {
		t.Fatal("garbage token should fail")
	}
	if strings.Contains(err.Error(), "0123456789abcdef") {
		t.Errorf("error message must not leak the secret: %v", err)
	}
}
