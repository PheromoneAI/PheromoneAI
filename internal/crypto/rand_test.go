package crypto

import (
	"strings"
	"testing"
)

func TestRandomBytes_LengthAndContent(t *testing.T) {
	b, err := RandomBytes(32)
	if err != nil {
		t.Fatalf("RandomBytes: %v", err)
	}
	if len(b) != 32 {
		t.Errorf("len = %d, want 32", len(b))
	}
}

func TestRandomBytes_NonPositiveRejected(t *testing.T) {
	if _, err := RandomBytes(0); err == nil {
		t.Error("expected error for n=0, got nil")
	}
}

// Scenario: 100 次调用无重复（CSPRNG 必须不产生碰撞）。
func TestRandomBytes_NoDuplicatesOver100Calls(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		b, err := RandomBytes(16)
		if err != nil {
			t.Fatalf("RandomBytes[%d]: %v", i, err)
		}
		key := string(b)
		if _, dup := seen[key]; dup {
			t.Fatalf("duplicate random bytes at iteration %d", i)
		}
		seen[key] = struct{}{}
	}
}

func TestRandomURLSafe_Length(t *testing.T) {
	s, err := RandomURLSafe(32)
	if err != nil {
		t.Fatalf("RandomURLSafe: %v", err)
	}
	// 32 bytes → RawURLEncoding → ceil(32*8/6)=43 chars, no padding.
	if len(s) != 43 {
		t.Errorf("len = %d, want 43", len(s))
	}
	if strings.ContainsAny(s, "+/=") {
		t.Errorf("URL-safe string must not contain +/=, got %q", s)
	}
}

func TestRandomURLSafe_NoDuplicates(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		s, err := RandomURLSafe(16)
		if err != nil {
			t.Fatalf("RandomURLSafe[%d]: %v", i, err)
		}
		if _, dup := seen[s]; dup {
			t.Fatalf("duplicate url-safe token at iteration %d", i)
		}
		seen[s] = struct{}{}
	}
}

func TestRandomBase62_AlphabetAndLength(t *testing.T) {
	s, err := RandomBase62(16)
	if err != nil {
		t.Fatalf("RandomBase62: %v", err)
	}
	const allowed = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	for _, r := range s {
		if !strings.ContainsRune(allowed, r) {
			t.Errorf("base62 string %q contains non-base62 char %q", s, r)
		}
	}
}

func TestRandomTokenWithPrefix(t *testing.T) {
	s, err := RandomTokenWithPrefix("agt", 16)
	if err != nil {
		t.Fatalf("RandomTokenWithPrefix: %v", err)
	}
	if !strings.HasPrefix(s, "agt-") {
		t.Errorf("token %q must start with agt-", s)
	}
	if len(s) <= len("agt-") {
		t.Errorf("token %q has empty body after prefix", s)
	}
}

// Scenario: base62Encode 对已知输入产出可预期输出（防止实现退化）。
func TestBase62Encode_KnownVector(t *testing.T) {
	// 1 byte 0x00 → "0"; 1 byte 0x01 → "1"
	if got := base62Encode([]byte{0}); got != "0" {
		t.Errorf("base62Encode(0) = %q, want 0", got)
	}
	if got := base62Encode([]byte{1}); got != "1" {
		t.Errorf("base62Encode(1) = %q, want 1", got)
	}
	// 0x3E (62) → "10" in base62 (one 62 = 1*62 + 0)
	if got := base62Encode([]byte{62}); got != "10" {
		t.Errorf("base62Encode(62) = %q, want 10", got)
	}
}
