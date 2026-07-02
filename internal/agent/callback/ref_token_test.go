package callback

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

func testRefSigner(t *testing.T) *RefTokenSigner {
	t.Helper()
	return NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
}

// Scenario: sign → parse 往返，绑定字段保留，Type=ref_token，iss/aud 落位。
func TestRefToken_SignParseRoundTrip(t *testing.T) {
	s := testRefSigner(t)
	in := RefClaims{
		ThreadID:   "thread-abc",
		RunID:      "run-123",
		ToolCallID: "tc-1",
		MCPServer:  "audit-svc",
		ToolName:   "audit_publish",
	}
	tok, err := s.Sign(in, RefTokenTTL)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	out, err := s.Parse(tok)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if out.ThreadID != "thread-abc" {
		t.Errorf("thread_id = %q, want thread-abc", out.ThreadID)
	}
	if out.RunID != "run-123" {
		t.Errorf("run_id = %q, want run-123", out.RunID)
	}
	if out.ToolCallID != "tc-1" {
		t.Errorf("tool_call_id = %q, want tc-1", out.ToolCallID)
	}
	if out.MCPServer != "audit-svc" {
		t.Errorf("mcp_server = %q, want audit-svc", out.MCPServer)
	}
	if out.ToolName != "audit_publish" {
		t.Errorf("tool_name = %q, want audit_publish", out.ToolName)
	}
	if out.Type != string(crypto.ClaimRefToken) {
		t.Errorf("type = %q, want %q", out.Type, crypto.ClaimRefToken)
	}
	if out.Issuer != "pheromoneai" {
		t.Errorf("iss = %q, want pheromoneai", out.Issuer)
	}
	if len(out.Audience) != 1 || out.Audience[0] != "pheromoneai-web" {
		t.Errorf("aud = %v, want [pheromoneai-web]", out.Audience)
	}
	if out.ExpiresAt == nil {
		t.Error("exp should be set")
	}
}

// Scenario: 过期 → Parse 失败，且 errors.Is ErrRefTokenExpired + ErrInvalidToken。
func TestRefToken_ExpiredClassified(t *testing.T) {
	s := testRefSigner(t)
	tok, err := s.Sign(RefClaims{ThreadID: "t", RunID: "r"}, -time.Minute) // already expired
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	_, err = s.Parse(tok)
	if err == nil {
		t.Fatal("expired token should fail to parse")
	}
	if !errors.Is(err, ErrRefTokenExpired) {
		t.Errorf("error should wrap ErrRefTokenExpired, got: %v", err)
	}
	if !errors.Is(err, crypto.ErrInvalidToken) {
		t.Errorf("error should also wrap crypto.ErrInvalidToken, got: %v", err)
	}
}

// Scenario: 篡改签名 → invalid（非 expired）。
func TestRefToken_TamperedInvalid(t *testing.T) {
	s := testRefSigner(t)
	tok, _ := s.Sign(RefClaims{ThreadID: "t", RunID: "r"}, time.Hour)
	tampered := tok[:len(tok)-2] + "AA"
	_, err := s.Parse(tampered)
	if err == nil {
		t.Fatal("tampered token must fail")
	}
	if errors.Is(err, ErrRefTokenExpired) {
		t.Error("tampered token must not be classified as expired")
	}
	if !errors.Is(err, crypto.ErrInvalidToken) {
		t.Errorf("error should wrap ErrInvalidToken, got: %v", err)
	}
}

// Scenario: alg=none 攻击 → 拒绝。
func TestRefToken_RejectsAlgNone(t *testing.T) {
	claims := RefClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:   "pheromoneai",
			Audience: []string{"pheromoneai-web"},
		},
		Type:     string(crypto.ClaimRefToken),
		ThreadID: "t",
	}
	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	tok, err := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("forge alg=none: %v", err)
	}
	s := testRefSigner(t)
	if _, err := s.Parse(tok); err == nil {
		t.Fatal("alg=none token must be rejected")
	}
}

// Scenario: 不同 secret 签发 → 验签失败。
func TestRefToken_WrongSecretFails(t *testing.T) {
	s1 := testRefSigner(t)
	tok, _ := s1.Sign(RefClaims{ThreadID: "t", RunID: "r"}, time.Hour)
	s2 := NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("99999999999999999999999999999999"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
	if _, err := s2.Parse(tok); err == nil {
		t.Fatal("token signed with a different secret must fail")
	}
}

// Scenario: iss 不匹配 → 失败。
func TestRefToken_WrongIssuerFails(t *testing.T) {
	s := testRefSigner(t)
	tok, _ := s.Sign(RefClaims{ThreadID: "t", RunID: "r"}, time.Hour)
	other := NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "someone-else",
		Audience: "pheromoneai-web",
	})
	if _, err := other.Parse(tok); err == nil {
		t.Fatal("mismatched issuer must fail")
	}
}

// Scenario: Type != ref_token（如 access token）→ 拒绝。
func TestRefToken_RejectsWrongType(t *testing.T) {
	s := testRefSigner(t)
	// Hand-build a token with Type=access but otherwise valid signature.
	claims := RefClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "pheromoneai",
			Audience:  []string{"pheromoneai-web"},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Type:     string(crypto.ClaimAccess),
		ThreadID: "t",
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if _, err := s.Parse(tok); err == nil {
		t.Fatal("access-typed token must not be accepted as a ref_token")
	}
}

// Scenario: 空 secret → Sign/Parse 返回 ErrWeakSignerSecret。
func TestRefToken_EmptySecret(t *testing.T) {
	s := NewRefTokenSigner(crypto.SignerConfig{})
	if _, err := s.Sign(RefClaims{ThreadID: "t"}, time.Hour); !errors.Is(err, crypto.ErrWeakSignerSecret) {
		t.Errorf("Sign with empty secret should return ErrWeakSignerSecret, got: %v", err)
	}
	if _, err := s.Parse("anything"); !errors.Is(err, crypto.ErrWeakSignerSecret) {
		t.Errorf("Parse with empty secret should return ErrWeakSignerSecret, got: %v", err)
	}
}

// Scenario: 错误消息不泄露 secret。
func TestRefToken_ErrorDoesNotLeakSecret(t *testing.T) {
	s := testRefSigner(t)
	_, err := s.Parse("garbage")
	if err == nil {
		t.Fatal("garbage token should fail")
	}
	if strings.Contains(err.Error(), "0123456789abcdef") {
		t.Errorf("error must not leak the secret: %v", err)
	}
}
