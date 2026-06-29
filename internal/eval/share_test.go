package eval

import (
	"testing"
	"time"
)

func TestGenerateShareToken_FormatAndUniqueness(t *testing.T) {
	tok1, err := GenerateShareToken()
	if err != nil {
		t.Fatalf("GenerateShareToken: %v", err)
	}
	if len(tok1) != 43 {
		t.Fatalf("token length = %d, want 43 (32 bytes base64url no padding)", len(tok1))
	}
	tok2, _ := GenerateShareToken()
	if tok1 == tok2 {
		t.Fatalf("two tokens equal — randomness broken")
	}
	for _, r := range tok1 {
		if !isURLSafeRune(r) {
			t.Fatalf("token has non-url-safe char %q", r)
		}
	}
}

// isURLSafeRune reports whether r is in the base64 RawURL alphabet
// (A-Za-z0-9-_). base64url uses '-' and '_' in place of '+' and '/'.
func isURLSafeRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z':
		return true
	case r >= 'A' && r <= 'Z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '-' || r == '_':
		return true
	}
	return false
}

func TestShareExpiry_Default30Days(t *testing.T) {
	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	exp := ShareExpiry(now)
	want := now.Add(30 * 24 * time.Hour)
	if !exp.Equal(want) {
		t.Fatalf("ShareExpiry = %v, want %v", exp, want)
	}
}

func TestShareExpiry_CustomTTL(t *testing.T) {
	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	exp := ShareExpiry(now, 7*24*time.Hour)
	want := now.Add(7 * 24 * time.Hour)
	if !exp.Equal(want) {
		t.Fatalf("custom ShareExpiry = %v, want %v", exp, want)
	}
}

func TestIsExpired(t *testing.T) {
	now := time.Now()
	if IsExpired(now.Add(time.Hour), now) {
		t.Fatal("future expiry should not be expired")
	}
	if !IsExpired(now.Add(-time.Hour), now) {
		t.Fatal("past expiry should be expired")
	}
}

func TestHashSharePassword_Verify(t *testing.T) {
	hash, err := HashSharePassword("s3cret")
	if err != nil {
		t.Fatalf("HashSharePassword: %v", err)
	}
	if hash == "" || hash == "s3cret" {
		t.Fatal("hash empty or equals plaintext")
	}
	if !VerifySharePassword(hash, "s3cret") {
		t.Fatal("VerifySharePassword should accept correct password")
	}
	if VerifySharePassword(hash, "wrong") {
		t.Fatal("VerifySharePassword should reject wrong password")
	}
}

func TestHashSharePassword_UniqueSalts(t *testing.T) {
	h1, _ := HashSharePassword("same")
	h2, _ := HashSharePassword("same")
	if h1 == h2 {
		t.Fatal("bcrypt should produce different hashes for same password (salt)")
	}
}
