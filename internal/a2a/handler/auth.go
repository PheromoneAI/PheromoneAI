// Package handler implements the Gateway A2A HTTP endpoints: the .well-known
// Agent Card endpoint, the /a2a/agents catalog, and /a2a/tasks/send|get|cancel.
// The routes mount on the gateway's root group behind the A2AAuth middleware,
// which accepts a Service Token (X-Service-Token, internal agent-to-agent) OR a
// user JWT (direct user call) OR an external Bearer/HMAC credential. The
// middleware writes the resolved caller identity into the gin context.
package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Context keys set by A2AAuth so the A2A handlers can read the caller identity.
const (
	// CtxA2ACallerAgentID is the calling agent's id (Service Token / Bearer /
	// HMAC). Empty when a user JWT called directly.
	CtxA2ACallerAgentID = "a2a_caller_agent_id"
	// CtxA2ACallerTeamID is the calling agent's team (Service Token only; the
	// Bearer/HMAC path leaves it empty and the handler resolves it from the
	// agent row when needed).
	CtxA2ACallerTeamID = "a2a_caller_team_id"
	// CtxA2ACallerUserID is the user id (JWT only; empty for Service Token).
	CtxA2ACallerUserID = "a2a_caller_user_id"
	// CtxA2AAuthMethod is which credential path authenticated the request
	// ("service_token" | "jwt" | "bearer" | "hmac").
	CtxA2AAuthMethod = "a2a_auth_method"
)

// ServiceTokenVerifier verifies an X-Service-Token and returns the caller
// agent_id + team_id. *a2a.ServiceTokenSigner satisfies it.
type ServiceTokenVerifier interface {
	VerifyToken(token string) (agentID, teamID string, err error)
}

// ExternalVerifier is the Bearer/HMAC verification surface A2AAuth uses
// (a subset of *credentials.Authenticator). Declared so a test can inject a
// fake without spinning up the credentials Authenticator.
type ExternalVerifier interface {
	VerifyBearer(ctx context.Context, token string) (agentID string, scopes []string, tokenID string, err error)
	VerifyHMAC(ctx context.Context, accessKey, timestamp, nonce, signature string, body []byte) (string, error)
}

// AuthDeps carries the credential verifiers A2AAuth tries in order.
type AuthDeps struct {
	// ServiceToken verifies X-Service-Token. nil → service-token path disabled.
	ServiceToken ServiceTokenVerifier
	// JWT is the user-JWT middleware (admin/gateway shared). nil → JWT path
	// disabled (the A2A endpoints then require a Service Token or Bearer/HMAC).
	JWT gin.HandlerFunc
	// External verifies Bearer/HMAC credentials. nil → external path disabled.
	External ExternalVerifier
}

// A2AAuth returns a gin middleware that authenticates an A2A request via Service
// Token (preferred for internal agent-to-agent) → external Bearer/HMAC → JWT
// (direct user). On success it sets the caller identity context keys. On failure
// it renders 401 service_token_invalid/expired (Service Token) or the
// credential's own error.
func A2AAuth(deps AuthDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 1. Service Token (X-Service-Token) — internal agent-to-agent.
		if tok := strings.TrimSpace(c.GetHeader("X-Service-Token")); tok != "" && deps.ServiceToken != nil {
			aid, tid, err := deps.ServiceToken.VerifyToken(tok)
			if err != nil {
				respondA2AErr(c, a2a.ServiceTokenHTTPError(err))
				return
			}
			c.Set(CtxA2ACallerAgentID, aid)
			c.Set(CtxA2ACallerTeamID, tid)
			c.Set(CtxA2AAuthMethod, "service_token")
			c.Next()
			return
		}
		// 2. External Bearer/HMAC (agt-* token or HMAC headers).
		if deps.External != nil && (hasBearerAgt(c) || hasHMACHeaders(c)) {
			aid, method, err := verifyExternal(c, deps.External)
			if err != nil {
				respondA2AErr(c, err)
				return
			}
			c.Set(CtxA2ACallerAgentID, aid)
			c.Set(CtxA2AAuthMethod, method)
			c.Next()
			return
		}
		// 3. JWT (direct user call).
		if deps.JWT != nil {
			deps.JWT(c)
			if c.IsAborted() {
				return
			}
			c.Set(CtxA2ACallerUserID, c.GetString("user_id"))
			c.Set(CtxA2AAuthMethod, "jwt")
			return
		}
		respondA2AErr(c, a2a.ErrServiceTokenInvalid)
	}
}

// hasBearerAgt reports whether the Authorization is a Bearer agt-* token.
func hasBearerAgt(c *gin.Context) bool {
	return strings.HasPrefix(c.GetHeader("Authorization"), "Bearer agt-")
}

// hasHMACHeaders reports whether any HMAC header is present.
func hasHMACHeaders(c *gin.Context) bool {
	return c.GetHeader("X-Agent-Id") != "" ||
		c.GetHeader("X-Timestamp") != "" ||
		c.GetHeader("X-Nonce") != "" ||
		c.GetHeader("X-Signature") != ""
}

// verifyExternal tries Bearer then HMAC and returns the resolved agent_id +
// method. The A2A endpoints resolve the target agent per-request from the body,
// so the credentials Authenticator's agent_mismatch/agent_disabled post-checks
// do NOT apply here (they are URL-:id-based).
func verifyExternal(c *gin.Context, v ExternalVerifier) (string, string, error) {
	if b := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "); b != "" && hasBearerAgt(c) {
		aid, _, _, err := v.VerifyBearer(c.Request.Context(), b)
		if err == nil {
			return aid, "bearer", nil
		}
		// Bearer present but invalid; fall through to HMAC if headers exist.
	}
	if hasHMACHeaders(c) {
		body := readBody(c)
		aid, err := v.VerifyHMAC(c.Request.Context(),
			c.GetHeader("X-Agent-Id"), c.GetHeader("X-Timestamp"),
			c.GetHeader("X-Nonce"), c.GetHeader("X-Signature"), body)
		if err != nil {
			return "", "", err
		}
		return aid, "hmac", nil
	}
	return "", "", credentials.ErrUnauthorized
}

// readBody returns the request body bytes and restores the stream so downstream
// handlers can re-read it. HMAC signs the raw body.
func readBody(c *gin.Context) []byte {
	if c.Request.Body == nil {
		return nil
	}
	buf, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(buf))
	return buf
}

// respondA2AErr renders an *httperr.Error (or a generic 401) and aborts.
func respondA2AErr(c *gin.Context, err error) {
	he := a2a.ErrServiceTokenInvalid
	var target *httperr.Error
	if errors.As(err, &target) {
		he = target
	}
	c.AbortWithStatusJSON(he.Status, gin.H{
		"error":    he.Code,
		"message":  he.Message,
		"trace_id": c.GetString("trace_id"),
	})
}

// callerAgentID reads the resolved caller agent id from context ("" for a user
// JWT direct call).
func callerAgentID(c *gin.Context) string {
	v, _ := c.Get(CtxA2ACallerAgentID)
	id, _ := v.(string)
	return id
}

// callerTeamID reads the caller's team id (Service Token path only).
func callerTeamID(c *gin.Context) string {
	v, _ := c.Get(CtxA2ACallerTeamID)
	id, _ := v.(string)
	return id
}

// callerUserID reads the caller's user id (JWT path only).
func callerUserID(c *gin.Context) string {
	v, _ := c.Get(CtxA2ACallerUserID)
	id, _ := v.(string)
	return id
}

// authMethod reads which credential path authenticated the request.
func authMethod(c *gin.Context) string {
	v, _ := c.Get(CtxA2AAuthMethod)
	m, _ := v.(string)
	return m
}
