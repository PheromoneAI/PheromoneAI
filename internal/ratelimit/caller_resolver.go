// Package ratelimit implements the per-Agent 4-dimension quota enforcement
// (RPM / per-user daily / per-user hourly / total tokens) for the external
// /api/v1/* API, plus the Worker-side token reconciler that corrects the
// Gateway's pre-allocation against the real run usage.
//
// Design (openspec/changes/add-rate-limit-quota/design.md):
//   - The QuotaMiddleware mounts only on gateway /api/v1/agents/:id/runs/*.
//     Sandbox (admin route) + eval (admin route) + a2a (gateway /a2a/*) never
//     pass through it, so the middleware does NOT inspect runs.metadata_json.
//   - Checks run RPM → per-user daily/hourly → token pre-allocation, in that
//     order; any breach is a 429 (or a soft-limit warn).
//   - Redis is fail-open: any Redis error → log + metric + c.Next() (no 429),
//     and token_preallocated is left unset so the Worker does not reconcile.
package ratelimit

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"

	a2ahandler "github.com/PheromoneAI/pheromoneai/internal/a2a/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	httpservermw "github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
)

// ErrCallerUnknown is returned by ResolveCaller when no caller identity is
// present in the context. The middleware renders it as 403 caller_unknown.
var ErrCallerUnknown = errors.New("caller_unknown")

// ResolveCaller builds the caller identity string used as the per-user quota
// bucket key, by priority (design §103 / spec "caller 解析优先级"):
//  1. API Token id (Bearer hit; HMAC has none) → "token:<id>"
//  2. user_id (JWT)                            → "user:<id>"
//  3. caller_agent_id (A2A Service Token)     → "agent:<id>"
//
// uid (IM channel) is a v0.2 placeholder and intentionally not wired (no IM
// auth middleware exists yet). Returns ErrCallerUnknown when none are set.
//
// ResolveCaller takes a context (not *gin.Context) so it is unit-testable
// without a gin engine; the middleware extracts the values from the gin
// context via the same ctx-key constants the auth middlewares set.
func ResolveCaller(ctx context.Context) (string, error) {
	if tok := ctxKey(ctx, credentials.CtxAPITokenID); tok != "" {
		return "token:" + tok, nil
	}
	if uid := ctxKey(ctx, httpservermw.CtxUserID); uid != "" {
		return "user:" + uid, nil
	}
	if aid := ctxKey(ctx, a2ahandler.CtxA2ACallerAgentID); aid != "" {
		return "agent:" + aid, nil
	}
	return "", ErrCallerUnknown
}

// ctxKey reads a string value the auth middlewares stored under key. gin.Context
// values are also reachable via context.Context (gin.Context implements the
// stdlib context interface and stores c.Set values there), so this works for
// both a *gin.Context passed from the middleware and a plain ctx in tests.
func ctxKey(ctx context.Context, key string) string {
	if ginCtx, ok := ctx.(*gin.Context); ok {
		v, _ := ginCtx.Get(key)
		s, _ := v.(string)
		return s
	}
	v := ctx.Value(key)
	s, _ := v.(string)
	return s
}
