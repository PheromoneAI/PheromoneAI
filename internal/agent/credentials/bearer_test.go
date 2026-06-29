package credentials

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
)

// bearerTokenCharset is the allowed character set for a generated bearer token
// (the agt- prefix plus a base62 body). base62 uses [0-9A-Za-z]; the prefix adds
// a single '-'.
var bearerTokenCharset = regexp.MustCompile(`^agt-[0-9A-Za-z]+$`)

func TestGenerateBearerTokenFormat(t *testing.T) {
	t.Parallel()
	gt, err := GenerateBearerToken()
	if err != nil {
		t.Fatalf("GenerateBearerToken: %v", err)
	}
	if !strings.HasPrefix(gt.Token, "agt-") {
		t.Fatalf("token %q must start with agt-", gt.Token)
	}
	if !bearerTokenCharset.MatchString(gt.Token) {
		t.Fatalf("token %q contains characters outside [A-Za-z0-9-]", gt.Token)
	}
	// SHA-256 hex is 64 chars.
	if len(gt.TokenHash) != 64 {
		t.Fatalf("token_hash len = %d, want 64", len(gt.TokenHash))
	}
	// prefix is the first 8 chars of the token (includes the agt- prefix).
	if gt.TokenPrefix != gt.Token[:8] {
		t.Fatalf("token_prefix = %q, want %q", gt.TokenPrefix, gt.Token[:8])
	}
	// hash must equal SHA-256(token) hex.
	sum := sha256.Sum256([]byte(gt.Token))
	if gt.TokenHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("token_hash %q != SHA-256(token) %q", gt.TokenHash, hex.EncodeToString(sum[:]))
	}
}

func TestGenerateBearerTokenUniqueness(t *testing.T) {
	t.Parallel()
	seen := make(map[string]bool, 256)
	for i := 0; i < 256; i++ {
		gt, err := GenerateBearerToken()
		if err != nil {
			t.Fatalf("GenerateBearerToken[%d]: %v", i, err)
		}
		if seen[gt.Token] {
			t.Fatalf("duplicate token generated at iteration %d: %q", i, gt.Token)
		}
		seen[gt.Token] = true
	}
}
