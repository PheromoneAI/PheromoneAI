package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// reauthFreshness is how recently the caller's JWT must have been issued for a
// verification_token to be minted (AWS "recently authenticated" model). The
// frontend re-runs OIDC prompt=login to obtain a freshly-issued JWT before
// calling this endpoint; v0.1 does not implement password re-entry (GitHub
// OAuth has no password).
const reauthFreshness = 5 * time.Minute

// verificationTokenBytes is the CSPRNG length for a verification_token (hex →
// 64 chars). Stored in Redis keyed by user_id + token, one-time.
const verificationTokenBytes = 32

// verificationRequest is the body for POST /api/auth/verification-token. v0.1
// accepts an empty body — the second factor is the freshness of the caller's
// JWT (iat), re-established by the frontend via OIDC prompt=login. The password
// field is reserved for v0.2 (when a local password exists).
type verificationRequest struct {
	Password string `json:"password"`
}

// verificationTokenResponse carries the one-time verification_token.
type verificationTokenResponse struct {
	VerificationToken string `json:"verification_token"`
	ExpiresIn         int    `json:"expires_in"`
}

// issueVerificationToken handles POST /api/auth/verification-token. Requires
// the caller's JWT to have been issued within reauthFreshness (recent
// re-authentication); on success it mints a one-time verification_token stored
// in Redis (owner-bound, 5min TTL) for the SK reveal second factor.
func (h *Handler) issueVerificationToken(c *gin.Context) {
	// v0.1 accepts an optional password (reserved for v0.2 local-password
	// re-auth); the second factor is the freshness of the caller's JWT (iat).
	var req verificationRequest
	_ = c.ShouldBindJSON(&req) // body is optional; ignore parse errors
	uid := h.userID(c)
	if uid == "" {
		httperr.Respond(c, credentials.ErrReauthenticationRequired)
		return
	}
	// Freshness check: the JWT iat must be within reauthFreshness of now.
	claims := middleware.ClaimsFromContext(c)
	if claims == nil || claims.IssuedAt == nil {
		httperr.Respond(c, credentials.ErrReauthenticationRequired)
		return
	}
	age := time.Since(claims.IssuedAt.Time)
	if age < 0 || age > reauthFreshness {
		httperr.Respond(c, credentials.ErrReauthenticationRequired)
		return
	}

	// Mint the verification_token (random hex, not a JWT).
	tok, err := crypto.RandomURLSafe(verificationTokenBytes)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	key := verificationKey(uid, tok)
	if err := h.rdb.Set(c.Request.Context(), key, "1", verificationTokenTTL).Err(); err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	respond(c, http.StatusOK, verificationTokenResponse{
		VerificationToken: tok,
		ExpiresIn:         int(verificationTokenTTL.Seconds()),
	})
}

// verificationKey is the Redis key for a user's verification_token.
// verify:{user_id}:{token} — owner-bound so a token minted for one user cannot
// be used to reveal another user's SK.
func verificationKey(userID, token string) string {
	return "verify:" + userID + ":" + token
}
