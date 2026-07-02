package credentials

import "github.com/PheromoneAI/pheromoneai/pkg/httperr"

// Credential error codes (spec: 错误码集合). 401/403 responses carry error +
// message + trace_id and do not reveal the specific failure reason (to avoid
// letting an attacker probe via trial and error).
var (
	// ErrUnauthorized is the generic external-auth failure (no/invalid creds).
	ErrUnauthorized = httperr.New(401, "unauthorized", "authentication required")
	// ErrSignatureInvalid is returned when an HMAC signature does not match.
	ErrSignatureInvalid = httperr.New(401, "signature_invalid", "signature verification failed")
	// ErrNonceReused is returned when an HMAC nonce was already seen (replay).
	ErrNonceReused = httperr.New(401, "nonce_reused", "nonce has already been used")
	// ErrTimestampDrift is returned when X-Timestamp is outside the ±5min skew.
	ErrTimestampDrift = httperr.New(401, "timestamp_drift", "timestamp is outside the allowed skew")
	// ErrVerificationRequired is returned when reveal lacks a valid
	// verification_token (missing, expired, or already consumed).
	ErrVerificationRequired = httperr.New(401, "verification_required", "a fresh verification token is required")
	// ErrReauthenticationRequired is returned by /api/auth/verification-token
	// when the caller's JWT was not issued recently enough (AWS
	// "recently authenticated" model). Frontend re-runs OIDC prompt=login.
	ErrReauthenticationRequired = httperr.New(401, "reauthentication_required", "recent re-authentication is required")
	// ErrAgentMismatch is 403 when the URL agent_id != credential's agent_id.
	ErrAgentMismatch = httperr.New(403, "agent_mismatch", "credential does not belong to this agent")
	// ErrAgentDisabled is 403 when the agent is not published (draft/disabled/
	// archived) or soft-deleted; the unified code avoids leaking the status.
	ErrAgentDisabled = httperr.New(403, "agent_disabled", "agent is not available")
	// ErrTokenNotFound is 404 for an unknown bearer token id.
	ErrTokenNotFound = httperr.New(404, "token_not_found", "token not found")

	// Store-level sentinel errors (not all are HTTP-facing directly).
	ErrBearerNotFound = httperr.New(404, "token_not_found", "bearer token not found")
	ErrAKSKNotFound   = httperr.New(404, "aksk_not_found", "no access key found for this agent")
	ErrAgentNotFound  = httperr.New(404, "agent_not_found", "agent not found")
)
