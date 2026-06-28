package crypto

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func testKey() []byte {
	// 32 zero bytes — valid AES-256 key shape for tests only.
	return make([]byte, 32)
}

// Scenario: encrypt-decrypt 往返。
func TestCipher_EncryptDecryptRoundTrip(t *testing.T) {
	c, err := NewCipher(testKey())
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	plain := "sk-ant-very-secret-api-key-12345"
	ct, err := c.EncryptString(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if ct == plain {
		t.Error("ciphertext must not equal plaintext")
	}
	got, err := c.DecryptString(ct)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if got != plain {
		t.Errorf("round-trip = %q, want %q", got, plain)
	}
}

// Scenario: 同一明文两次加密结果不同（nonce 随机）。
func TestCipher_EncryptIsRandomized(t *testing.T) {
	c, _ := NewCipher(testKey())
	a, _ := c.EncryptString("same")
	b, _ := c.EncryptString("same")
	if a == b {
		t.Error("two encryptions of the same plaintext must differ (random nonce)")
	}
}

// Scenario: 错误 key 解密失败（用 key A 加密，key B 解密）。
func TestCipher_DecryptWithWrongKeyFails(t *testing.T) {
	enc, _ := NewCipher(testKey())
	ct, _ := enc.EncryptString("secret")

	wrongKey := make([]byte, 32)
	for i := range wrongKey {
		wrongKey[i] = 0xFF
	}
	dec, err := NewCipher(wrongKey)
	if err != nil {
		t.Fatalf("NewCipher(wrong): %v", err)
	}
	if _, err := dec.DecryptString(ct); err == nil {
		t.Error("decrypt with wrong key must fail (auth tag mismatch)")
	}
}

// Scenario: 改一字节 ciphertext → 解密失败（防篡改）。
func TestCipher_DecryptTamperedCiphertextFails(t *testing.T) {
	c, _ := NewCipher(testKey())
	ct, _ := c.EncryptString("secret")

	raw, err := base64.StdEncoding.DecodeString(ct)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	// flip a byte in the ciphertext body (after the nonce)
	tampered := make([]byte, len(raw))
	copy(tampered, raw)
	tampered[len(tampered)-1] ^= 0x01
	tamperedB64 := base64.StdEncoding.EncodeToString(tampered)

	if _, err := c.DecryptString(tamperedB64); err == nil {
		t.Error("decrypt of tampered ciphertext must fail")
	}
}

// Scenario: 非法 base64 → 解密失败。
func TestCipher_DecryptInvalidBase64Fails(t *testing.T) {
	c, _ := NewCipher(testKey())
	if _, err := c.DecryptString("!!!not-base64!!!"); err == nil {
		t.Error("decrypt of invalid base64 must fail")
	}
}

// Scenario: ciphertext 过短（< nonce 长度）→ 失败。
func TestCipher_DecryptTruncatedFails(t *testing.T) {
	c, _ := NewCipher(testKey())
	short := base64.StdEncoding.EncodeToString([]byte("tooshort"))
	if _, err := c.DecryptString(short); err == nil {
		t.Error("decrypt of truncated ciphertext must fail")
	}
}

// Scenario: key 长度非 32 → ErrInvalidKey。
func TestNewCipher_RejectsBadKeyLength(t *testing.T) {
	cases := []int{0, 16, 24, 31, 33, 64}
	for _, n := range cases {
		_, err := NewCipher(make([]byte, n))
		if err == nil {
			t.Errorf("NewCipher(%d bytes) should fail, got nil", n)
		} else if !errors.Is(err, ErrInvalidKey) {
			t.Errorf("NewCipher(%d) err = %v, want ErrInvalidKey", n, err)
		}
	}
}

// Scenario: 错误消息明确（不暴露明文，但说明失败原因）。
func TestCipher_ErrorMessagesAreExplicit(t *testing.T) {
	c, _ := NewCipher(testKey())
	_, err := c.DecryptString("!!!")
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("error %v should explain the base64 decode failure", err)
	}
}
