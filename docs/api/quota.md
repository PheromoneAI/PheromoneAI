# Quota Management API

Admin endpoints to configure and observe an Agent's quota. All mount on the
admin JWT group behind `RequireAgentRole`. The QuotaMiddleware itself runs on
the **gateway** `/api/v1/agents/:id/runs/*` (no management needed — it reads
`agent_quotas`).

Base path: `/api/agents/:name/quota` (admin binary, port 8080).

## GET /api/agents/:name/quota

Role: admin / write / read. Returns the quota config, or the default
`{enabled: false, ...}` when no row exists.

```json
{
  "agent_id": "agent-1",
  "enabled": true,
  "soft_limit": false,
  "total_tokens_limit": 100000,
  "total_tokens_window": "month",
  "per_user_daily_limit": 1000,
  "per_user_hourly_limit": 100,
  "rpm_limit": 60,
  "updated_by": "u_admin"
}
```

A limit of `0` means unlimited on that dimension.

## PUT /api/agents/:name/quota

Role: admin. UPSERTs the quota config. `updated_by` is set to the operator's
user_id. The cache is invalidated so the next request re-reads. All fields
optional; omitted limits stay unlimited.

```bash
curl -X PUT http://localhost:8080/api/agents/rewriter/quota \
  -H "Authorization: Bearer $JWT" \
  -H "Content-Type: application/json" \
  -d '{
    "enabled": true,
    "rpm_limit": 60,
    "per_user_daily_limit": 1000,
    "total_tokens_limit": 100000,
    "total_tokens_window": "month",
    "soft_limit": false
  }'
```

`total_tokens_window` must be `day` / `week` / `month` (else `400 invalid_window`).

## DELETE /api/agents/:name/quota

Role: admin. Removes the quota row; the Agent returns to unlimited. Audit logged.

## GET /api/agents/:name/quota/usage

Role: admin / write / read. Live usage from Redis: current token counter (for
the configured window), current-minute RPM, and top callers (today, up to 20).

```json
{
  "agent_id": "agent-1",
  "window": "month",
  "tokens_used": 52341,
  "rpm_current": 12,
  "top_callers": [
    {"caller": "token:abc", "count": 421},
    {"caller": "user:u_1", "count": 88}
  ]
}
```

`caller` is the resolved identity (`token:<id>` / `user:<id>` / `agent:<id>`).

## GET /api/agents/:name/quota/history?days=7

Role: admin / write / read. Per-day usage from the `runs` table (UTC day buckets),
**excluding** sandbox + eval runs. `days` defaults to 7, clamped to [1, 90].

```json
{
  "agent_id": "agent-1",
  "days": 7,
  "points": [
    {"day": "2026-06-29T00:00:00Z", "requests": 410, "tokens": 41200},
    {"day": "2026-06-30T00:00:00Z", "requests": 88, "tokens": 9800}
  ]
}
```

## Error codes

| Code | HTTP | When |
|------|------|------|
| `agent_not_found` | 404 | `:name` does not resolve |
| `agent_name_ambiguous` | 400 | `:name` matches multiple agents (specify a team) |
| `invalid_window` | 400 | `total_tokens_window` not day/week/month |
| `invalid_body` | 400 | malformed JSON |

## Gateway-side enforcement (read-only here)

These are enforced by the QuotaMiddleware on `/api/v1/agents/:id/runs/*`, not
managed via this API — documented for clients:

| Code | HTTP | When |
|------|------|------|
| `rpm_exceeded` | 429 | RPM limit breached |
| `user_quota_exceeded` | 429 | per-user daily/hourly breached |
| `tokens_exceeded` | 429 | token pre-allocation breached |
| `caller_unknown` | 403 | no caller identity (auth misconfig) |

429 responses include `Retry-After` + `X-RateLimit-*` headers. See
[quota-design.md](../quota-design.md) for the pre-allocation + reconcile algorithm.
