package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

type createShareRequest struct {
	Password string `json:"password"`
}

// createShareLink generates a 30-day share token (optional bcrypt password)
// for an eval run report.
func (h *Handler) createShareLink(c *gin.Context) {
	run, err := h.store.GetEvalRun(c.Request.Context(), c.Param("rid"))
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	agentID, ok := h.resolveAgentID(c)
	if !ok {
		return
	}
	if run.AgentID != agentID {
		httperr.Respond(c, evalErrToHTTP(eval.ErrEvalRunNotFound))
		return
	}
	var req createShareRequest
	_ = c.ShouldBindJSON(&req)

	token, err := eval.GenerateShareToken()
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	link := eval.ShareLinkDTO{
		ShareToken: token,
		EvalRunID:  run.EvalRunID,
		CreatedBy:  h.userID(c),
		ExpiresAt:  eval.ShareExpiry(time.Now()),
	}
	if req.Password != "" {
		hash, err := eval.HashSharePassword(req.Password)
		if err != nil {
			httperr.Respond(c, err)
			return
		}
		link.RequirePassword = true
		link.PasswordHash = hash
	}
	if _, err := h.store.CreateShareLink(c.Request.Context(), link); err != nil {
		httperr.Respond(c, err)
		return
	}
	respond(c, http.StatusCreated, gin.H{
		"share_token": token,
		"share_url":   "/share/eval/" + token,
		"expires_at":  link.ExpiresAt,
	})
}

// getShareLink is the public (no-JWT) share endpoint. It validates the token +
// expiry + optional password, returns the eval report, and bumps access stats
// async.
func (h *Handler) getShareLink(c *gin.Context) {
	token := c.Param("token")
	link, err := h.store.GetShareLink(c.Request.Context(), token)
	if err != nil {
		if errors.Is(err, eval.ErrShareTokenInvalid) {
			httperr.Respond(c, httperr.New(http.StatusUnauthorized, "share_token_invalid", "share token is invalid"))
			return
		}
		httperr.Respond(c, err)
		return
	}
	if eval.IsExpired(link.ExpiresAt, time.Now()) {
		httperr.Respond(c, httperr.New(http.StatusGone, "share_token_expired", "share link has expired"))
		return
	}
	if link.RequirePassword {
		pw := c.GetHeader("X-Share-Password")
		if pw == "" || !eval.VerifySharePassword(link.PasswordHash, pw) {
			httperr.Respond(c, httperr.New(http.StatusUnauthorized, "share_password_required", "a valid X-Share-Password header is required"))
			return
		}
	}
	run, err := h.store.GetEvalRun(c.Request.Context(), link.EvalRunID)
	if err != nil {
		httperr.Respond(c, evalErrToHTTP(err))
		return
	}
	results, _ := h.store.GetEvalRunResults(c.Request.Context(), link.EvalRunID)
	steps, _ := h.store.GetEvalStepResultsByRun(c.Request.Context(), link.EvalRunID)

	// Async access bump (never blocks the response). Use a fresh background ctx:
	// the request ctx is cancelled when the handler returns, but the bookkeeping
	// should still complete.
	go func() {
		_ = h.store.IncrementShareAccess(context.Background(), token)
	}()

	respond(c, http.StatusOK, gin.H{"run": run, "results": results, "steps": steps})
}
