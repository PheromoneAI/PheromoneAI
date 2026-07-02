package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

func testCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

// Scenario: 加密 → 解密 → 明文一致。
func TestKeyManager_RoundTrip(t *testing.T) {
	km := NewKeyManager(testCipher(t))
	plain := "sk-ant-api03-deadbeef-cafe"
	ct, err := km.EncryptAPIKey(plain)
	if err != nil {
		t.Fatalf("EncryptAPIKey: %v", err)
	}
	if ct == plain {
		t.Fatal("ciphertext equals plaintext")
	}
	got, err := km.DecryptAPIKey(ct)
	if err != nil {
		t.Fatalf("DecryptAPIKey: %v", err)
	}
	if got != plain {
		t.Fatalf("round-trip mismatch: got %q want %q", got, plain)
	}
}

// Scenario: 同一明文两次加密产生不同密文（随机 nonce）。
func TestKeyManager_DifferentCiphertexts(t *testing.T) {
	km := NewKeyManager(testCipher(t))
	a, _ := km.EncryptAPIKey("sk-same")
	b, _ := km.EncryptAPIKey("sk-same")
	if a == b {
		t.Fatal("two encryptions of the same plaintext produced identical ciphertext")
	}
}

// Scenario: 用错误密钥解密 → ErrDecryptionFailed。
func TestKeyManager_WrongKeyFails(t *testing.T) {
	enc := NewKeyManager(testCipher(t))
	ct, _ := enc.EncryptAPIKey("sk-secret")

	other, err := crypto.NewCipher(bytes32(1)) // different key
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	dec := NewKeyManager(other)
	if _, err := dec.DecryptAPIKey(ct); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("err = %v, want ErrDecryptionFailed", err)
	}
}

// Scenario: 损坏密文 → ErrDecryptionFailed。
func TestKeyManager_TamperedFails(t *testing.T) {
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-secret")
	if _, err := km.DecryptAPIKey(ct + "x"); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("err = %v, want ErrDecryptionFailed", err)
	}
}

// Scenario: MaskAPIKey 前3+…+后4；≤7 全 *。
func TestMaskAPIKey(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"sk-ant-api03-ABCD", "sk-…ABCD"},
		{"abcdef", "******"},   // len 6 → all *
		{"abcdefg", "*******"}, // len 7 → all *
		{"abcdefgh", "abc…efgh"},
		{"", ""},
	}
	for _, c := range cases {
		got := MaskAPIKey(c.in)
		if got != c.want {
			t.Errorf("MaskAPIKey(%q) = %q, want %q", c.in, got, c.want)
		}
		// preview must never contain the full key when len > 7.
		if len(c.in) > 7 && strings.Contains(c.in, got) && got == c.in {
			t.Errorf("MaskAPIKey leaked full key: %q", got)
		}
	}
}

// bytes32 returns a 32-byte slice filled with v (a non-zero test key).
func bytes32(v byte) []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = v
	}
	return b
}
