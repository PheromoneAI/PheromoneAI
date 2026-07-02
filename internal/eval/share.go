package eval

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// ShareDefaultTTL is the default lifetime of an eval share link. The 30-day
// window matches the snapshot nature of eval reports (business review happens
// within a month); after expiry the link 410s and the user re-evaluates.
const ShareDefaultTTL = 30 * 24 * time.Hour

// shareTokenBytes = 32 bytes → 43 base64url chars (no padding), 2^256 strength.
const shareTokenBytes = 32

// GenerateShareToken returns a URL-safe random token (43 chars) for a share
// link. base64 RawURLEncoding (no padding) so it sits cleanly in a URL path.
func GenerateShareToken() (string, error) {
	b := make([]byte, shareTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ShareExpiry returns the expiry timestamp for a share link created at `now`,
// using the default 30-day TTL unless an explicit ttl is passed.
func ShareExpiry(now time.Time, ttl ...time.Duration) time.Time {
	d := ShareDefaultTTL
	if len(ttl) > 0 && ttl[0] > 0 {
		d = ttl[0]
	}
	return now.Add(d)
}

// IsExpired reports whether a share link's expiry has passed as of `now`.
func IsExpired(expiresAt, now time.Time) bool {
	return !now.Before(expiresAt)
}

// HashSharePassword bcrypt-hashes a share-link password. Delegates to the shared
// crypto helper (bcrypt cost 12) so share passwords follow the same hardening as
// user passwords.
func HashSharePassword(plain string) (string, error) {
	if plain == "" {
		return "", errors.New("empty password")
	}
	return crypto.HashPassword(plain)
}

// VerifySharePassword reports whether plain matches the stored bcrypt hash.
func VerifySharePassword(hash, plain string) bool {
	if hash == "" {
		return false
	}
	return crypto.ComparePassword(hash, plain) == nil
}
