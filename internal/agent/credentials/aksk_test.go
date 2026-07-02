package credentials

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

func TestGenerateAKSKFormat(t *testing.T) {
	t.Parallel()
	a, err := GenerateAKSK()
	if err != nil {
		t.Fatalf("GenerateAKSK: %v", err)
	}
	if !strings.HasPrefix(a.AccessKey, "AK-") {
		t.Fatalf("access_key %q must start with AK-", a.AccessKey)
	}
	// AK- + 16 hex chars = 19 chars total.
	if len(a.AccessKey) != 19 {
		t.Fatalf("access_key len = %d, want 19", len(a.AccessKey))
	}
	hexPart := a.AccessKey[3:]
	if !isHex(hexPart) {
		t.Fatalf("access_key body %q is not hex", hexPart)
	}
	if a.SecretKey == "" {
		t.Fatal("secret_key must not be empty")
	}
}

func TestGenerateAKSKUniqueness(t *testing.T) {
	t.Parallel()
	seenAK := make(map[string]bool, 128)
	seenSK := make(map[string]bool, 128)
	for i := 0; i < 128; i++ {
		a, err := GenerateAKSK()
		if err != nil {
			t.Fatalf("GenerateAKSK[%d]: %v", i, err)
		}
		if seenAK[a.AccessKey] {
			t.Fatalf("duplicate access_key at %d: %q", i, a.AccessKey)
		}
		if seenSK[a.SecretKey] {
			t.Fatalf("duplicate secret_key at %d: %q", i, a.SecretKey)
		}
		seenAK[a.AccessKey] = true
		seenSK[a.SecretKey] = true
	}
}

// fakeCipher builds a deterministic AES-256-GCM cipher for round-trip tests so
// the suite does not depend on a real PHEROMONEAI_CRYPTO_ENCRYPTION_KEY env var.
func fakeCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	key := sha256.Sum256([]byte("test-key-credentials"))
	c, err := crypto.NewCipher(key[:])
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

func TestEncryptDecryptSKRoundTrip(t *testing.T) {
	t.Parallel()
	c := fakeCipher(t)
	plain := "super-secret-sk-value"
	ct, err := EncryptSK(c, plain)
	if err != nil {
		t.Fatalf("EncryptSK: %v", err)
	}
	if ct == plain {
		t.Fatal("ciphertext must not equal plaintext")
	}
	got, err := DecryptSK(c, ct)
	if err != nil {
		t.Fatalf("DecryptSK: %v", err)
	}
	if got != plain {
		t.Fatalf("DecryptSK = %q, want %q", got, plain)
	}
}

func TestDecryptSKWrongKey(t *testing.T) {
	t.Parallel()
	encrypter := fakeCipher(t)
	other := sha256.Sum256([]byte("different-key"))
	decrypter, err := crypto.NewCipher(other[:])
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	ct, err := EncryptSK(encrypter, "secret")
	if err != nil {
		t.Fatalf("EncryptSK: %v", err)
	}
	if _, err := DecryptSK(decrypter, ct); err == nil {
		t.Fatal("DecryptSK with wrong key must fail")
	}
}

var hexRe = regexp.MustCompile(`^[0-9a-f]+$`)

func isHex(s string) bool { return hexRe.MatchString(s) }

func TestAccessKeyMatchesGeneration(t *testing.T) {
	t.Parallel()
	// Regenerate and confirm the body derives from 8 random bytes (16 hex chars).
	a, err := GenerateAKSK()
	if err != nil {
		t.Fatalf("GenerateAKSK: %v", err)
	}
	if len(a.AccessKey) != len(fmt.Sprintf("AK-%s", strings.Repeat("a", 16))) {
		t.Fatalf("access_key length mismatch: %q", a.AccessKey)
	}
	// hex.DecodeString confirms it is valid hex of the expected width.
	if _, err := hex.DecodeString(a.AccessKey[3:]); err != nil {
		t.Fatalf("access_key body not decodable hex: %v", err)
	}
}
