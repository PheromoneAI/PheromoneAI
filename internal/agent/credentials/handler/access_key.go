package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// verificationTokenTTL is the validity window of a verification_token (spec:
// 5 分钟). The reveal second factor consumes it within this window.
const verificationTokenTTL = 5 * time.Minute

// accessKeyResponse is the masked AK/SK view (no SK).
type accessKeyResponse struct {
	AccessKey string `json:"access_key"`
	HasSecret bool   `json:"has_secret"`
	CreatedAt string `json:"created_at"`
}

// getAccessKey handles GET /api/agents/:name/access-key. Returns the access key
// + has_secret flag; SHALL NOT return the SK.
func (h *Handler) getAccessKey(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	aksk, err := h.store.GetAKSK(c.Request.Context(), agentID)
	if err != nil {
		if errors.Is(err, credentials.ErrAKSKNotFound) {
			httperr.Respond(c, credentials.ErrAKSKNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusOK, accessKeyResponse{
		AccessKey: aksk.AccessKey,
		HasSecret: aksk.SecretKeyEncrypted != "",
		CreatedAt: formatTime(aksk.CreatedAt),
	})
}

// revealRequest is the body for POST /api/agents/:name/access-key/reveal.
type revealRequest struct {
	VerificationToken string `json:"verification_token"`
}

// revealResponse carries the plaintext SK (display_once).
type revealResponse struct {
	AccessKey   string `json:"access_key"`
	SecretKey   string `json:"secret_key"`
	DisplayOnce bool   `json:"display_once"`
	Warning     string `json:"warning"`
}

// revealSecretKey handles POST /api/agents/:name/access-key/reveal. Requires a
// valid verification_token (5min, Redis-stored, one-time, owner-bound). On
// success it decrypts + returns the SK and writes an INFO audit log; the token
// is consumed (DEL) so it cannot be reused (spec: SK 二次验证).
func (h *Handler) revealSecretKey(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	var req revealRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.VerificationToken == "" {
		httperr.Respond(c, credentials.ErrVerificationRequired)
		return
	}
	uid := h.userID(c)
	if uid == "" {
		httperr.Respond(c, credentials.ErrVerificationRequired)
		return
	}
	// Consume the token: GETDEL so a concurrent/second reveal fails. The key is
	// owner-bound (verify:{user_id}:{token}), so a token minted for another user
	// never matches here.
	key := verificationKey(uid, req.VerificationToken)
	got, err := h.rdb.GetDel(c.Request.Context(), key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			httperr.Respond(c, credentials.ErrVerificationRequired)
			return
		}
		httperr.Respond(c, err)
		return
	}
	if got == "" {
		httperr.Respond(c, credentials.ErrVerificationRequired)
		return
	}
	aksk, err := h.store.GetAKSK(c.Request.Context(), agentID)
	if err != nil {
		if errors.Is(err, credentials.ErrAKSKNotFound) {
			httperr.Respond(c, credentials.ErrAKSKNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	sk, err := credentials.DecryptSK(h.cipher, aksk.SecretKeyEncrypted)
	if err != nil {
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	ip, ua := clientMeta(c)
	h.logger.Info("sk_revealed",
		"agent_id", agentID,
		"operator_user_id", uid,
		"ip", ip,
		"user_agent", ua,
	)
	respond(c, http.StatusOK, revealResponse{
		AccessKey:   aksk.AccessKey,
		SecretKey:   sk,
		DisplayOnce: true,
		Warning:     displayOnceWarning,
	})
}

// resetResponse carries the new plaintext SK (display_once).
type resetResponse struct {
	AccessKey   string `json:"access_key"`
	SecretKey   string `json:"secret_key"`
	DisplayOnce bool   `json:"display_once"`
	Warning     string `json:"warning"`
}

// resetAccessKey handles POST /api/agents/:name/access-key/reset. Generates a
// fresh AK/SK, overwrites the stored pair, and returns the new SK once. Writes
// a WARN audit log so Loki alert rules can match credential rotation.
func (h *Handler) resetAccessKey(c *gin.Context) {
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	sk, ak, err := h.store.ResetAKSK(c.Request.Context(), agentID)
	if err != nil {
		if errors.Is(err, credentials.ErrAKSKNotFound) {
			httperr.Respond(c, credentials.ErrAKSKNotFound)
			return
		}
		httperr.Respond(c, err)
		return
	}
	ip, ua := clientMeta(c)
	h.logger.Warn("aksk_reset",
		"agent_id", agentID,
		"operator_user_id", h.userID(c),
		"ip", ip,
		"user_agent", ua,
	)
	respond(c, http.StatusOK, resetResponse{
		AccessKey:   ak,
		SecretKey:   sk,
		DisplayOnce: true,
		Warning:     displayOnceWarning,
	})
}
