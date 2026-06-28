package crypto

import (
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// bcryptCost is the bcrypt work factor (~250ms on modern hardware). bcrypt is
// used only for occasional password checks (eval share-link passwords), so the
// latency is acceptable. Tuned to the industry-recommended floor for 2024+.
const bcryptCost = 12

// HashPassword returns a bcrypt hash of plain. The hash embeds a fresh random
// salt and the cost, so the same input never yields the same output.
func HashPassword(plain string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", fmt.Errorf("crypto: hash password: %w", err)
	}
	return string(h), nil
}

// ComparePassword returns nil if plain matches hashed, a non-nil error
// otherwise. bcrypt.CompareHashAndPassword runs in constant time.
func ComparePassword(hashed, plain string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(hashed), []byte(plain)); err != nil {
		return fmt.Errorf("crypto: password mismatch: %w", err)
	}
	return nil
}
