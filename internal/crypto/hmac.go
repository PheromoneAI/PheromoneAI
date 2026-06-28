package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// hmacMaxSkew is the maximum allowed clock drift between signer and verifier.
// Replay protection beyond this window is the caller's job (nonce dedup via
// Redis); here we only reject obviously stale timestamps.
const hmacMaxSkew = 5 * 60 // 5 minutes, in seconds

// ErrHMACVerify is returned when an HMAC signature does not match or the
// timestamp is outside the allowed skew window.
var ErrHMACVerify = errors.New("hmac verification failed")

// SignRequest computes the HMAC-SHA256 signature of a request for AK/SK auth.
//
// The signed string is HMAC-SHA256(secretKey, body || timestamp || nonce),
// base64-encoded. body is the raw request JSON (not a hash) so the verifier
// re-derives the exact bytes. timestamp is a Unix-second string; nonce is the
// client-chosen single-use value. The concatenation order is part of the
// public contract external integrators must implement.
func SignRequest(secretKey string, body []byte, timestamp, nonce string) string {
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write(body)
	mac.Write([]byte(timestamp))
	mac.Write([]byte(nonce))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyRequest checks a signature from SignRequest in constant time
// (hmac.Equal) to prevent timing attacks, and rejects timestamps outside the
// ±5min skew window. nonce dedup is NOT done here — the gateway middleware
// records nonces in Redis; this function only validates the cryptographic
// binding.
func VerifyRequest(secretKey string, body []byte, timestamp, nonce, signature string) error {
	if err := checkTimestamp(timestamp); err != nil {
		return err
	}
	want, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("%w: signature is not valid base64", ErrHMACVerify)
	}
	gotMAC := hmac.New(sha256.New, []byte(secretKey))
	gotMAC.Write(body)
	gotMAC.Write([]byte(timestamp))
	gotMAC.Write([]byte(nonce))
	got := gotMAC.Sum(nil)
	if !hmac.Equal(got, want) {
		return fmt.Errorf("%w: signature mismatch", ErrHMACVerify)
	}
	return nil
}

// checkTimestamp rejects non-numeric or out-of-skew timestamps. now is injected
// for testability; production callers pass time.Now().Unix().
func checkTimestamp(timestamp string) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: timestamp not an integer", ErrHMACVerify)
	}
	now := time.Now().Unix()
	diff := now - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > hmacMaxSkew {
		return fmt.Errorf("%w: timestamp out of %ds skew window", ErrHMACVerify, hmacMaxSkew)
	}
	return nil
}
