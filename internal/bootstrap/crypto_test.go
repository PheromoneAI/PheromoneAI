package bootstrap

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// validCryptoCfg returns a config with well-formed encryption key + JWT secret.
func validCryptoCfg() *config.Config {
	return &config.Config{
		App: config.AppConfig{Name: "pheromoneai", Env: "dev"},
		Crypto: config.CryptoConfig{
			EncryptionKey: base64.StdEncoding.EncodeToString(make([]byte, 32)),
		},
		JWT: config.JWTConfig{
			Secret:    "0123456789abcdef0123456789abcdef",
			Issuer:    "pheromoneai",
			Audience:  "pheromoneai-web",
			AccessTTL: 24 * time.Hour,
		},
	}
}

// Scenario: 带 Signer 构建 → Cipher + Signer 都就绪。
func TestBuildCrypto_WithSigner(t *testing.T) {
	cfg := validCryptoCfg()

	c, err := BuildCrypto(cfg, true)
	if err != nil {
		t.Fatalf("BuildCrypto: %v", err)
	}
	if c.Cipher == nil {
		t.Error("Cipher should be initialized")
	}
	if c.Signer == nil {
		t.Error("Signer should be initialized when wantSigner=true")
	}

	// Sanity: signer round-trips.
	tok, err := c.Signer.Sign(crypto.Claims{UserID: "u"}, time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if _, err := c.Signer.Parse(tok); err != nil {
		t.Errorf("Parse: %v", err)
	}
}

// Scenario: 不带 Signer 构建（worker 模式）→ 只有 Cipher。
func TestBuildCrypto_WithoutSigner(t *testing.T) {
	cfg := validCryptoCfg()

	c, err := BuildCrypto(cfg, false)
	if err != nil {
		t.Fatalf("BuildCrypto: %v", err)
	}
	if c.Cipher == nil {
		t.Error("Cipher should be initialized")
	}
	if c.Signer != nil {
		t.Error("Signer should be nil when wantSigner=false")
	}
}

// Scenario: 加密密钥非合法 base64 → 返回 error（不 exit）。
func TestBuildCrypto_BadEncryptionKey(t *testing.T) {
	cfg := validCryptoCfg()
	cfg.Crypto.EncryptionKey = "!!!not-base64!!!"

	_, err := BuildCrypto(cfg, false)
	if err == nil {
		t.Fatal("expected error for bad encryption key, got nil")
	}
}

// Scenario: 加密密钥长度错 → 返回 error。
func TestBuildCrypto_WrongKeyLength(t *testing.T) {
	cfg := validCryptoCfg()
	cfg.Crypto.EncryptionKey = base64.StdEncoding.EncodeToString(make([]byte, 16))

	_, err := BuildCrypto(cfg, false)
	if err == nil {
		t.Fatal("expected error for 16-byte key, got nil")
	}
	if !errors.Is(err, crypto.ErrInvalidKey) {
		t.Errorf("error should wrap crypto.ErrInvalidKey, got: %v", err)
	}
}

// Scenario: wantSigner=true 但 jwt.secret 空 → 返回 error。
func TestBuildCrypto_EmptyJWTSecret(t *testing.T) {
	cfg := validCryptoCfg()
	cfg.JWT.Secret = ""

	_, err := BuildCrypto(cfg, true)
	if err == nil {
		t.Fatal("expected error for empty jwt secret with wantSigner=true, got nil")
	}
	if !errors.Is(err, crypto.ErrWeakSignerSecret) {
		t.Errorf("error should wrap ErrWeakSignerSecret, got: %v", err)
	}
	if !strings.Contains(err.Error(), "signer") {
		t.Errorf("error %q should mention signer", err.Error())
	}
}
