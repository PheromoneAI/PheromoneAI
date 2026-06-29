# Quota & Rate Limiting Design

The external `/api/v1/agents/:id/runs/*` API is guarded by a 4-dimension
per-Agent quota enforced at the Gateway and reconciled at the Worker. This doc
covers the dimensions, the pre-allocation/reconcile algorithm, soft-limit mode,
and the fail-open policy. For the management API see [api/quota.md](api/quota.md).

## 4 dimensions

`agent_quotas` (one row per Agent, PK = agent_id) stores the config:

| Dimension | Column | Redis key | TTL |
|-----------|--------|-----------|-----|
| RPM | `rpm_limit` | `quota:{agent}:rpm:{yyyymmddhhmm}` | 65s |
| Per-user daily | `per_user_daily_limit` | `quota:{agent}:user:{caller}:d:{yyyymmdd}` | 25h |
| Per-user hourly | `per_user_hourly_limit` | `quota:{agent}:user:{caller}:h:{yyyymmddhh}` | 65min |
| Total tokens | `total_tokens_limit` (+ `total_tokens_window` day/week/month) | `quota:{agent}:tokens:{window}` | EXPIREAT window boundary (UTC) |

A limit of 0 / NULL means **unlimited** on that dimension (the middleware skips
it). `enabled=false` (or no row) short-circuits the whole middleware.

### Check order

RPM → per-user daily → per-user hourly → token pre-allocation. Cheapest first;
a dimension breach aborts before the next dimension's Redis op. Token is last
because it needs an input-size estimate and a rollback (DECRBY) on breach.

## caller resolution

`ResolveCaller` picks the per-user bucket key by priority:

1. **API Token** (Bearer hit) → `token:<token_id>` — per-token isolation so one
   token's abuse does not drain another's bucket. HMAC has no token_id (falls
   through).
2. **JWT user** → `user:<user_id>`
3. **A2A** (Service Token) → `agent:<caller_agent_id>`

None → `403 caller_unknown`. The Authenticator middleware writes
`auth_api_token_id` into the gin context on a Bearer hit so the QuotaMiddleware
can read it.

## Token pre-allocation + reconcile

The Gateway cannot know the real token cost before the LLM runs, so it
**pre-allocates** an estimate (flat 1000 + len(body)/2, clamped 500-10000) and
INCR's the token counter. The estimate + window land in `runs.metadata_json`:

```json
{"token_preallocated": 1019, "quota_window": "month", "caller_id": "token:abc"}
```

After the run finishes, the Worker **Reconciler** corrects the counter:

| run.status | action |
|------------|--------|
| `success` | `delta = real_total_tokens − preallocated` → IncrTokens(delta) (may be negative) |
| `failed` / `cancelled` / `timeout` | DecrTokens(preallocated) — full refund |
| sandbox / eval (metadata flag) | skip (those routes bypass QuotaMiddleware) |

Sandbox (`/api/agents/:name/sandbox/runs/stream`, admin route) and eval
(admin route) never pass through QuotaMiddleware, so they are not counted. A2A
calls hit the **target** agent's quota (caller = `agent:<caller>`); the caller
agent's quota was already charged when it received the original request.

Reconcile failures (Redis down) are WARN'd + metric'd and never block the run.

## Soft-limit mode

`soft_limit=true` turns a breach into an observation instead of a 429:

- the counter still INCR's (real usage is recorded),
- `agent_quota_breach_total{agent_id, dimension}` +1,
- `metadata.quota_warn_dimensions=[...]` is set,
- the Worker writes a `quota_warn` run_event,
- the request proceeds normally.

Use this to gray-release a quota and see how many real users would be limited
before switching to a hard limit.

## Fail-open

Redis is the rate-limit store; if it is down, the QuotaMiddleware **fails open**:
logs ERROR, increments `agent_quota_redis_errors_total`, and `c.Next()` (no 429).
`token_preallocated` is left unset so the Worker does not reconcile a phantom
allocation. Rationale: a Redis outage is an infrastructure problem; users should
not be locked out, and brief overage (minutes) is recoverable from the `runs`
table.

## Cache

`agent_quotas` is wrapped in a 30s TTL LRU (per Gateway instance) so the
middleware does not hit PG per request. PUT/DELETE on the same instance
Invalidate; cross-instance staleness is bounded by the 30s TTL (Pub/Sub
broadcast is a v0.2 non-goal).

## Response headers

On a passing request the middleware sets `X-RateLimit-Limit/Remaining-{RPM,Daily,
Hourly,Tokens}` (and `X-RateLimit-Reset-RPM` epoch). On a 429 it adds
`Retry-After` (seconds to the window boundary) and a body with
`error`/`dimension`/`limit`/`observed`/`retry_after_seconds`.

## Callback IP limiter

The async-MCP-callback route (`/api/v1/callbacks/mcp/*`) is NOT behind the
Authenticator (external MCP servers hold no AK/SK); a separate fixed per-IP RPM
limiter (default 60/min/IP, key `callback:rpm:{ip}:{yyyymmddhhmm}`) guards
against abuse. Fail-open like the main middleware.
