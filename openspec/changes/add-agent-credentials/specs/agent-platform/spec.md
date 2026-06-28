# Spec Delta: agent-platform

## ADDED Requirements

### Requirement: Bearer Token 生成与存储

系统 SHALL 生成 32 字节随机 Bearer Token，格式 `agt-{base62}`，存储 SHA-256 哈希与前 8 字符前缀，明文仅创建时返回一次。

#### Scenario: 生成格式

- **WHEN** `credentials.GenerateBearerToken()` 调用
- **THEN** 返回 `Token` 字符串以 `agt-` 开头，主体为 base62 编码的 32 字节随机
- **AND** `TokenHash` 为 `SHA-256(Token)` 的 hex 编码（64 字符）
- **AND** `TokenPrefix` 为 Token 前 8 字符

#### Scenario: 创建端点响应

- **WHEN** Agent Admin POST `/api/agents/{name}/tokens` 提交 `{name, scopes?, expires_at?}`
- **THEN** Gateway 生成 token → INSERT agent_api_tokens(token_hash, token_prefix, name, scopes, expires_at, created_by, created_at)
- **AND** 响应 201 + `{id, token, name, token_prefix, scopes, expires_at, display_once: true, warning: "..."}`
- **AND** SHALL NOT 在 DB 存储明文 token

#### Scenario: 列表脱敏

- **WHEN** GET `/api/agents/{name}/tokens`
- **THEN** 返回数组，每项含 `id, name, token_prefix, scopes, created_at, last_used_at, expires_at, revoked_at`
- **AND** SHALL NOT 包含 token 完整值或 token_hash

#### Scenario: 吊销（软删除）

- **WHEN** Agent Admin DELETE `/api/agents/{name}/tokens/{id}`
- **THEN** UPDATE agent_api_tokens SET revoked_at = NOW()
- **AND** 不物理删除（保留审计）
- **AND** 写 `slog.Info("token_revoked", agent_id, token_id, operator_user_id)`
- **AND** 此后用该 token 的外部 API 调用立即 401

### Requirement: AK/SK 生成与加密存储

系统 SHALL 在 Agent 首次 publish 自动生成 AK/SK，AK 明文存 `agents.access_key`，SK AES-256-GCM 加密存 `agents.secret_key_encrypted`。

#### Scenario: 首次 publish 触发

- **GIVEN** Agent.access_key IS NULL
- **WHEN** publish handler 调用 `credentials.OnFirstPublish(ctx, tx, agent_id)`
- **THEN** 生成 AK (`AK-{8字节 hex}`，19 字符) + SK (32 字节随机的 base62 编码)
- **AND** 同事务内 UPDATE agents SET access_key=$ak, secret_key_encrypted=Encrypt($sk)
- **AND** 同事务 INSERT agent_api_tokens 一条默认 Bearer Token (name="default", scopes=null, expires_at=null)
- **AND** 返回 SK 明文 + Bearer 明文给 publish handler

#### Scenario: publish 响应携带明文

- **WHEN** Agent 首次 publish 成功
- **THEN** AgentResponse body 含 `secret_key` (SK 明文) + `default_bearer_token` (Bearer 明文)
- **AND** body 含 `display_once: true` 与 警示文字
- **AND** 后续 publish（status disabled → published）不再生成新凭证、响应不含这两个字段

#### Scenario: 重置 AK/SK

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reset`
- **THEN** 生成新 AK/SK，UPDATE agents
- **AND** `last_rotated_at = NOW()`
- **AND** 响应一次性返回新 SK + `display_once: true`
- **AND** 写 `slog.Warn("aksk_reset", agent_id, operator_user_id, ip)` (WARN 级以便接告警)

### Requirement: SK 二次验证

系统 SHALL 在查看 SK（reveal）前要求二次验证，通过短期 verification_token（5 分钟，Redis 存储，一次性）实现。

#### Scenario: 生成 verification_token

- **WHEN** 用户 POST `/api/auth/verification-token`
- **AND** 已通过最近 1 分钟内 OIDC 重新签发的 JWT 验证（前端使用 `prompt=login` 重新走流程）
- **THEN** Gateway 生成 verification_token（32 字节 hex），SETEX Redis `verify:{user_id}:{token}` 300 秒
- **AND** 返回 `{verification_token}`

#### Scenario: reveal SK 成功

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reveal` body `{verification_token}`
- **AND** Redis 中存在该 token 且 owner = 当前 user_id
- **THEN** Gateway DEL 该 Redis key（一次性使用）
- **AND** 解密 secret_key_encrypted 返回完整 SK
- **AND** 写 `slog.Info("sk_revealed", agent_id, user_id, ip, user_agent)`

#### Scenario: verification_token 缺失或过期

- **WHEN** body 不含 verification_token 或 Redis 中不存在
- **THEN** 返回 401 `verification_required`
- **AND** 不解密 SK / 不写审计日志

#### Scenario: verification_token 被复用

- **WHEN** 同一 verification_token 第二次提交
- **THEN** 第一次后已 DEL，第二次查 Redis 返回 nil → 401 `verification_required`

### Requirement: 外部认证中间件

系统 SHALL 提供 `Authenticator.AuthMiddleware()`，按 Bearer 优先、HMAC 回落 的顺序校验外部请求，校验失败统一返回 401。

#### Scenario: Bearer 通过

- **WHEN** 外部请求 header `Authorization: Bearer agt-xxx`
- **THEN** 中间件计算 SHA-256(token)
- **AND** SELECT agent_api_tokens WHERE token_hash=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())
- **AND** 命中 → set ctx 中 agent_id + scopes，异步更新 last_used_at
- **AND** 不再进行 HMAC 校验

#### Scenario: Bearer 失败回落 HMAC

- **WHEN** 请求无 Authorization header 或 Bearer 校验未命中
- **AND** header 同时含 `X-Agent-Id`、`X-Timestamp`、`X-Nonce`、`X-Signature`
- **THEN** 中间件进入 HMAC 流程

#### Scenario: HMAC 时间戳校验

- **WHEN** 当前服务端时间与 X-Timestamp（Unix 秒）差 > 300 秒
- **THEN** 返回 401，错误码 `timestamp_drift`

#### Scenario: HMAC nonce 防重放

- **WHEN** HMAC 校验进行到 nonce 检查
- **THEN** 执行 Redis `SET nonce:{agent_id}:{nonce} 1 NX EX 300`
- **AND** 返回 `nil`（已存在）→ 401 `nonce_reused`
- **AND** 返回 `OK` → 继续

#### Scenario: HMAC 签名验证

- **WHEN** nonce 通过
- **THEN** SELECT agents WHERE access_key=$ak，解密 secret_key_encrypted 得到 SK
- **AND** 计算 `expected = base64(HMAC-SHA256(body + "\n" + timestamp + "\n" + nonce, SK))`
- **AND** `X-Signature == expected` → 设置 ctx 通过
- **AND** 否则 → 401 `signature_invalid`

#### Scenario: URL 中 agent_id 不一致

- **WHEN** URL 路径含 `/api/v1/agents/{path_agent_id}/...`
- **AND** 认证通过的 token / AK 关联的 agent_id ≠ path_agent_id
- **THEN** 返回 403 `agent_mismatch`

#### Scenario: Agent 状态非 published

- **WHEN** 认证通过但目标 Agent.status ∈ {draft, disabled, archived} 或已软删
- **THEN** 返回 403 `agent_disabled`（统一错误码，不暴露具体状态）

#### Scenario: 双重凭证忽略 HMAC

- **WHEN** 请求同时含合法 Bearer 与 HMAC 头
- **THEN** 仅校验 Bearer，HMAC 头被忽略
- **AND** 不消耗 Redis nonce（因为根本未进入 HMAC 流程）

### Requirement: last_used_at 异步更新

系统 SHALL 在 Bearer 验证命中后异步批量更新 `agent_api_tokens.last_used_at`，避免每次请求触发同步写入。

#### Scenario: 批量更新

- **WHEN** Bearer 命中
- **THEN** 中间件将 `(token_id, now)` 推入内存队列
- **AND** 后台 goroutine 每 5 秒批量 UPDATE
- **AND** 不阻塞当前请求

#### Scenario: 进程退出丢失容忍

- **WHEN** Gateway 进程被 SIGTERM
- **THEN** Graceful shutdown 期间尽力刷盘剩余队列（最多等 2 秒）
- **AND** 仍可能丢失最近 5 秒内的 last_used_at 更新，业务可接受

### Requirement: OnFirstPublish 事务集成

系统 SHALL 让 `credentials.OnFirstPublish` 接受 `tx` 参数，与 `add-agent-crud-lifecycle` 的 publish handler 在同一 PG 事务内执行，避免 status=published 但凭证未生成的中间态。

#### Scenario: 事务一致性

- **GIVEN** publish handler 开启事务 tx
- **WHEN** 检测到 access_key IS NULL（首次发布）
- **THEN** 调用 `credentials.OnFirstPublish(ctx, tx, agent_id)` 传入 tx
- **AND** 函数内所有 SQL 用此 tx
- **AND** publish handler 在 status update 完成后 commit
- **AND** 任一步失败回滚整个事务，包括 status 改动与凭证写入

### Requirement: 凭证操作审计日志

系统 SHALL 在凭证 reset / reveal / revoke 操作后写结构化审计日志，包含操作人 / IP / UA，但 SHALL NOT 包含 SK / Token 明文或片段。

#### Scenario: reset 写 WARN

- **WHEN** AK/SK 重置成功
- **THEN** `slog.Warn("aksk_reset", agent_id, operator_user_id, ip, user_agent)`
- **AND** SHALL NOT 含 SK 任何字符
- **AND** WARN 级别便于 Loki 告警规则匹配

#### Scenario: reveal 写 INFO

- **WHEN** SK reveal 成功
- **THEN** `slog.Info("sk_revealed", agent_id, operator_user_id, ip, user_agent)`

#### Scenario: revoke 写 INFO

- **WHEN** Bearer Token 吊销
- **THEN** `slog.Info("token_revoked", agent_id, token_id, operator_user_id)`

### Requirement: 错误码集合

系统 SHALL 在外部认证子域使用统一错误码：

#### Scenario: 错误码表

- **WHEN** 外部认证失败
- **THEN** 错误码 ∈ 下列集合：
  - `unauthorized` (401) — 通用未认证
  - `signature_invalid` (401)
  - `nonce_reused` (401)
  - `timestamp_drift` (401)
  - `verification_required` (401)
  - `agent_mismatch` (403)
  - `agent_disabled` (403)
  - `token_not_found` (404)
- **AND** 响应 body 不暴露具体校验失败原因（避免攻击者通过试错推断）
- **AND** 401 / 403 错误信息统一含 `error`, `message`, `trace_id` 三字段
