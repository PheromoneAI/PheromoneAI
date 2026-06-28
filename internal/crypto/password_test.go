package crypto

import (
	"strings"
	"testing"
)

// Scenario: hash-compare 往返。
func TestPassword_HashCompareRoundTrip(t *testing.T) {
	plain := "correct horse battery staple"
	hashed, err := HashPassword(plain)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hashed == plain {
		t.Error("hash must not equal plaintext")
	}
	if !strings.HasPrefix(hashed, "$2") {
		t.Errorf("hash %q should be a bcrypt hash ($2...)", hashed)
	}
	if err := ComparePassword(hashed, plain); err != nil {
		t.Errorf("ComparePassword should match: %v", err)
	}
}

// Scenario: 同一明文两次 hash 结果不同（salt 随机）。
func TestPassword_HashIsSalted(t *testing.T) {
	a, _ := HashPassword("same")
	b, _ := HashPassword("same")
	if a == b {
		t.Error("two hashes of the same password must differ (random salt)")
	}
	// but both should verify against the plain
	if err := ComparePassword(a, "same"); err != nil {
		t.Errorf("a should verify: %v", err)
	}
	if err := ComparePassword(b, "same"); err != nil {
		t.Errorf("b should verify: %v", err)
	}
}

// Scenario: 错误密码 → 比对失败。
func TestPassword_WrongPasswordFails(t *testing.T) {
	hashed, _ := HashPassword("right")
	if err := ComparePassword(hashed, "wrong"); err == nil {
		t.Error("ComparePassword with wrong plain must fail")
	}
}
