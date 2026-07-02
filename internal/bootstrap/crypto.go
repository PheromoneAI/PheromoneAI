package bootstrap

import (
	"encoding/base64"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// Crypto holds the process-wide Cipher and (for JWT-domain components) Signer.
// admin and gateway use both; worker uses only the Cipher. cronjobs leaves both
// nil. Components obtain it via OpenCrypto after Run + Validate have confirmed
// the configured secrets are present and well-formed.
type Crypto struct {
	Cipher *crypto.Cipher
	Signer *crypto.Signer
}

// BuildCrypto builds the Cipher from cfg.Crypto.EncryptionKey and, when
// wantSigner is set, the Signer from cfg.JWT. It returns an error rather than
// exiting so it is unit-testable; OpenCrypto wraps it with fail-fast exit(2).
func BuildCrypto(cfg *config.Config, wantSigner bool) (*Crypto, error) {
	c := &Crypto{}

	key, err := base64.StdEncoding.DecodeString(cfg.Crypto.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("decode encryption key: %w", err)
	}
	cipher, err := crypto.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init AES cipher: %w", err)
	}
	c.Cipher = cipher

	if wantSigner {
		signer, err := crypto.NewSigner(crypto.SignerConfig{
			Secret:   []byte(cfg.JWT.Secret),
			Issuer:   cfg.JWT.Issuer,
			Audience: cfg.JWT.Audience,
		})
		if err != nil {
			return nil, fmt.Errorf("init jwt signer: %w", err)
		}
		c.Signer = signer
	}

	return c, nil
}

// OpenCrypto is the fail-fast wrapper around BuildCrypto used by cmd mains.
// A failure here is a startup-config failure (the secret was missing or
// malformed despite Validate), so it exits with code 2 to match the fail-fast
// contract.
func OpenCrypto(cfg *config.Config, wantSigner bool) *Crypto {
	c, err := BuildCrypto(cfg, wantSigner)
	if err != nil {
		exit2("%v", err)
	}
	return c
}
