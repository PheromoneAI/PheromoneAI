# pheromoneai API 参考

> 本文件随各 OpenSpec change 落地逐步补充。所有 admin 端点挂在 JWT（OIDC）鉴权域，端口 8080；gateway 外部端点挂在 Bearer/HMAC 域，端口 8081。路由归属总表见 [`openspec/ARCHITECTURE.md`](../openspec/ARCHITECTURE.md#2-路由归属总表)。

## 鉴权

- B 端后台请求携带 `Authorization: Bearer <JWT>`，JWT 由 `/api/auth/github/*` OIDC 流程签发（HS256）。
- 错误响应统一格式：`{"error": "<code>", "message": "<text>", "details": {...}, "trace_id": "<id>"}`。
- 403 响应仅返回错误码，不泄露当前/期望角色。

## Team

Team CRUD、成员管理、onboarding、平台 Admin 跨 Team 视图。实现：`internal/team`（handler 在 `internal/team/handler`），路由挂 admin。

### `POST /api/teams`

创建 Team。创建者在单一 PG 事务内自动成为 owner。

- 鉴权：JWT（任意已登录用户）
- Body：`{ "name": string, "description"?: string, "avatar"?: string }`
- 校验：`name` 1–128 字符、无控制字符（`invalid_team_name`）；`avatar` 为空或 `http(s)://` URL（`invalid_avatar_url`）
- 响应：`201` `TeamResponse`（`role` = `"owner"`）

### `GET /api/teams`

列出当前用户所属的 Team（含 `role`）。平台 Admin 仍按其 `team_members` 关系列出；跨 Team 视图用 `/api/admin/teams`。

- 鉴权：JWT
- 响应：`200` `{ "items": [TeamResponse], "total": int, "page": 1, "page_size": int }`

### `GET /api/teams/{tid}`

Team 详情 + 当前用户在该 Team 的角色。

- 鉴权：JWT + `RequireTeamRole(owner, admin, member)`
- 错误：`team_not_found` (404)、`team_role_denied` (403)

### `PATCH /api/teams/{tid}`

修改 name / description / avatar。

- 鉴权：JWT + `RequireTeamRole(owner)`
- Body：`{ "name"?: string, "description"?: string, "avatar"?: string }`（仅传字段被覆盖）
- 错误：`invalid_team_name` / `invalid_avatar_url` (400)、`team_not_found` (404)

### `DELETE /api/teams/{tid}`

软删除 Team。Team 下存在未软删 Agent 时拒绝。

- 鉴权：JWT + `RequireTeamRole(owner)`
- 行为：`CountAgentsByTeam > 0` → `409`；否则置 `deleted_at = NOW()` 并调 `rbac.InvalidateTeam`
- 错误：`team_has_agents` (409，`details.agent_count` 提示数量)
- 响应：`204`

### `GET /api/teams/{tid}/members`

列出 Team 成员（含 login / avatar）。

- 鉴权：JWT + `RequireTeamRole(owner, admin, member)`
- 响应：`200` `{ "items": [{ "user_id", "display_name", "avatar", "role", "joined_at" }], "total": int }`

### `POST /api/teams/{tid}/members`

添加成员。owner/admin 可调用；admin 不可授予 owner 角色。

- 鉴权：JWT + `RequireTeamRole(owner, admin)`
- Body：`{ "user_id": string, "role": "owner"|"admin"|"member" }`
- 行为：校验目标用户存在；已是成员拒绝；写入后调 `rbac.InvalidateTeam`
- 错误：`invalid_role` (400)、`cannot_grant_owner` (403)、`target_user_not_found` (404)、`member_exists` (409)
- 响应：`201` 新成员信息

### `PATCH /api/teams/{tid}/members/{uid}`

改成员角色。降级最后一个 Owner 被拒。

- 鉴权：JWT + `RequireTeamRole(owner)`
- Body：`{ "role": "owner"|"admin"|"member" }`
- 错误：`invalid_role` (400)、`last_owner` (409)
- 响应：`200` `{ "user_id", "role" }`

### `DELETE /api/teams/{tid}/members/{uid}`

移除成员。admin 不可移除 owner；移除最后一个 owner 被拒。

- 鉴权：JWT + `RequireTeamRole(owner, admin)`
- 错误：`cannot_remove_owner` (403)、`last_owner` (409)、`target_user_not_found` (404)
- 响应：`204`

### `GET /api/teams/{tid}/agents`

Team 下 Agent 列表。Phase 5（`add-agent-crud-lifecycle`）接管真实查询前的占位端点，返回空分页。

- 鉴权：JWT + `RequireTeamRole(owner, admin, member)`
- 响应：`200` `{ "items": [], "page": 1, "page_size": 20, "total": 0 }`

### `GET /api/onboarding`

首登引导。前端据此决定跳 `/onboarding` 还是 `/teams`。

- 鉴权：JWT
- 响应：`200` `{ "has_team": bool, "team_count": int, "suggestion": "create_team" | "ready" }`

### `GET /api/admin/teams`

平台 Admin 跨 Team 视图（不过滤 `team_members`）。

- 鉴权：JWT + `RequirePlatformAdmin`
- Query：`page`（默认 1）、`page_size`（默认 20，上限 100）、`include_deleted`（默认 `false`）
- 响应：`200` `{ "items": [TeamResponse], "total": int, "page": int, "page_size": int }`

### `POST /api/admin/teams/{tid}/owner`

平台 Admin 指派新 Owner（处理「唯一 Owner 离职」兜底场景）。

- 鉴权：JWT + `RequirePlatformAdmin`
- Body：`{ "user_id": string }`
- 行为：事务内 UPSERT `team_members` owner（已是成员则 UPDATE，否则 INSERT）；调 `rbac.InvalidateTeam`；写 `slog.Warn("admin_appointed_owner", ...)` 审计日志
- 错误：`team_not_found` (404)、`target_user_not_found` (404)
- 响应：`200` `{ "team_id", "user_id", "role": "owner" }`

### TeamResponse 字段

| 字段 | 类型 | 说明 |
|------|------|------|
| `team_id` | string | `team-` + base62 |
| `name` | string | |
| `description` | string | 无则空 |
| `avatar` | string | 无则空 |
| `member_count` | int | JOIN COUNT |
| `agent_count` | int | 仅未软删 Agent |
| `role` | string | 当前用户角色；平台 Admin 跨 Team 视图为 `"admin"`（虚拟） |
| `created_at` | RFC3339 | |
| `updated_at` | RFC3339 | |

### Team 错误码汇总

| code | HTTP | 触发 |
|------|:----:|------|
| `invalid_team_name` | 400 | name 空/超长/含控制字符 |
| `invalid_avatar_url` | 400 | avatar 非 http(s) URL |
| `invalid_role` | 400 | role 非 owner/admin/member |
| `team_not_found` | 404 | Team 不存在或已软删 |
| `target_user_not_found` | 404 | 加成员/指派 owner 时目标用户不存在 |
| `cannot_grant_owner` | 403 | 非 admin 端点尝试授予 owner |
| `cannot_remove_owner` | 403 | Team admin 尝试移除 owner |
| `team_has_agents` | 409 | 删除 Team 时仍有未软删 Agent |
| `member_exists` | 409 | 目标已是 Team 成员 |
| `last_owner` | 409 | 降级/移除最后一个 Owner |

## 外部 API（gateway，Bearer / HMAC 域）

> 实现于 `add-agent-external-api`。外部客户端通过 Bearer Token 或 AK/SK HMAC 调用已发布 Agent，发起 run 并取结果。挂在 gateway（端口 8081）的 `/api/v1` 路由组，中间件链 `Authenticator (Bearer/HMAC) → handler`（限流中间件由 `add-rate-limit-quota` Phase 8 接入）。Agent 状态校验在 Authenticator 内完成（`status==published` 且未软删，否则 `agent_disabled` 403）。

> ⚠ **v0.1-alpha 占位行为**：`stream` 端点当前只发 `pending` 事件后保持连接约 30 秒，再发 `timeout` 事件关闭；`wait` 端点轮询 `runs.status` 每 1 秒，5 分钟超时返回 504。真实 SSE 事件转发与 Worker 执行由 Phase 6（`add-gateway-sse-and-sandbox` / `add-worker-with-eino`）替换；URL、状态码、错误码、响应字段结构在升级后保持不变，客户端无需修改。

### 鉴权

- **Bearer**：`Authorization: Bearer <token>`（token 形如 `agt-...`，首次发布 Agent 时返回一次）。
- **HMAC（AK/SK）**：携带 `X-Agent-Id: <AK>`、`X-Timestamp`（Unix 秒，±5min 容差）、`X-Nonce`（一次性）、`X-Signature`（HMAC-SHA256，base64，签名串 = `body || timestamp || nonce`，无换行）。
- 双凭证：Bearer 命中则不再校验 HMAC；Bearer 失败但有 HMAC 头则回落 HMAC。
- URL 中的 `:id`（agent_id）必须与凭证所属 Agent 一致，否则 `agent_mismatch` 403。

### `POST /api/v1/agents/:id/runs/stream`

流式执行（SSE）。写一行 `runs`（status=pending），升级为 SSE，发 `pending` 事件，随后占位等待 30 秒发 `timeout` 事件关闭。

- 鉴权：Bearer 或 HMAC
- Body：`{ "input": [{"role":"user","content":"..."}], "thread_id"?: string }`（`input` 必填非空；`thread_id` 1-128 字符，缺省自动生成 `external-{agent_id}-{rand}`）
- 响应头：`Content-Type: text/event-stream`、`Cache-Control: no-cache`、`Connection: keep-alive`、`X-Accel-Buffering: no`
- 事件：
  - `event: pending` → `data: {"run_id":"run-..."}`
  - `event: timeout`（占位）→ `data: {"message":"worker_not_implemented"}`
- 客户端断连立即返回；已写入的 pending 行保留（Worker 仍可执行，可用 GET 查询）。

### `POST /api/v1/agents/:id/runs/wait`

同步等待执行。写 `runs` 行后轮询 `runs.status`（每 1 秒），命中终态返回 200，5 分钟超时返回 504。

- 鉴权：Bearer 或 HMAC
- Body：同 stream
- 响应 `200`：`RunResult`（见下）
- 响应 `504`：`run_timeout`（runs 行保留，Worker 仍可继续执行）

### `GET /api/v1/agents/:id/runs/:run_id`

查询 run 状态。按 `(run_id, agent_id)` 范围查询，跨 Agent 或不存在均返回 404（防枚举）。

- 鉴权：Bearer 或 HMAC
- 响应 `200`：`RunResult`
- 响应 `404`：`run_not_found`

### RunResult

| 字段 | 类型 | 说明 |
|------|------|------|
| `run_id` | string | `run-{base62}` |
| `agent_id` | string | |
| `thread_id` | string | |
| `status` | string | `pending`/`running`/`success`/`failed`/`cancelled`/`timeout`/`interrupted` |
| `started_at` | RFC3339? | Worker 起跑时间，可能为 null |
| `completed_at` | RFC3339? | 可能为 null |
| `output` | any? | status=success 时为 Agent 输出 |
| `input_tokens` / `output_tokens` / `total_tokens` | int | |
| `error_message` | string? | status=failed 时 |

### 外部 API 错误码汇总

| code | HTTP | 触发 |
|------|:----:|------|
| `empty_input` | 400 | body.input 缺失或空数组 |
| `invalid_thread_id` | 400 | thread_id >128 字符或含控制字符 |
| `agent_mismatch` | 403 | URL agent_id 与凭证所属 Agent 不一致 |
| `agent_disabled` | 403 | Agent 未发布（draft/disabled/archived）或已软删 |
| `run_not_found` | 404 | run 不存在或跨 Agent 查询 |
| `run_timeout` | 504 | wait 端点 5 分钟未达终态 |
| `unauthorized` / `signature_invalid` / `nonce_reused` / `timestamp_drift` | 401 | 透传 `add-agent-credentials` 认证错误 |

### 调用示例

Bearer：

```bash
curl -N -X POST https://api.pheromoneai.example.com/api/v1/agents/agent-abc/runs/stream \
  -H "Authorization: Bearer agt-xxxxxxxx" \
  -H "Content-Type: application/json" \
  -d '{"input":[{"role":"user","content":"你好"}]}'
```

HMAC（AK/SK）：

```bash
BODY='{"input":[{"role":"user","content":"你好"}]}'
TS=$(date +%s); NONCE=$(uuidgen)
SIG=$(printf '%s%s%s' "$BODY" "$TS" "$NONCE" | openssl dgst -sha256 -hmac "<SK>" -binary | base64)
curl -N -X POST https://api.pheromoneai.example.com/api/v1/agents/agent-abc/runs/wait \
  -H "X-Agent-Id: AK-xxxxxxxxxxxxxxxx" \
  -H "X-Timestamp: $TS" -H "X-Nonce: $NONCE" -H "X-Signature: $SIG" \
  -H "Content-Type: application/json" \
  -d "$BODY"
```

