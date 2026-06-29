# Change: Agent 凭证管理（Bearer Token + AK/SK）

## Why

`agent-platform` spec 定义了两种外部认证：

1. **Bearer Token**：32 字节随机串，SHA-256 哈希存储；明文仅创建时返回一次；支持 scopes 与过期时间
2. **AK/SK HMAC**：Agent 首次 publish 自动生成；SK AES-256-GCM 加密存储；HMAC-SHA256 签名验证；含 timestamp + nonce 防重放

`add-agent-crud-lifecycle` 在 publish 钩子中预留了 `credentials.OnFirstPublish` 调用，本 proposal 实现凭证生成、查看、重置、吊销的完整能力，以及外部认证中间件（实际接驳到外部 API 端点的工作由 `add-agent-external-api` 完成）。

## What Changes

- 新增 `internal/agent/credentials` 包：
  - `GenerateBearerToken(name, scopes, expiresAt) (token, hash, prefix)`
  - `GenerateAKSK() (accessKey, secretKey)`
  - `EncryptSK(plain) ([]byte, error)` / `DecryptSK(...)`
  - `VerifyBearer(ctx, token) (agentID, scopes, error)`
  - `VerifyHMAC(ctx, accessKey, timestamp, nonce, signature, body) (agentID, error)`
- 新增 sqlc 查询 `agent_api_tokens.sql`：增删查 + 异步更新 `last_used_at`
- 新增 handler：
  - `POST /api/agents/{name}/tokens` — 创建 Token（响应一次性返回明文）
  - `GET /api/agents/{name}/tokens` — 列表（仅前缀 / 元数据）
  - `DELETE /api/agents/{name}/tokens/{id}` — 吊销（置 revoked_at）
  - `GET /api/agents/{name}/access-key` — 查看 AK（不含 SK）
  - `POST /api/agents/{name}/access-key/reveal` — 二次验证后查看 SK
  - `POST /api/agents/{name}/access-key/reset` — 重置 AK/SK
- 提供 `credentials.OnFirstPublish(ctx, tx, agentID)` hook，被 publish handler 调用
- Nonce 防重放：Redis SET + 5 分钟过期
- 二次验证：v0.1 接受最近 5 分钟内的"原 JWT 重新签发"作为已验证凭据（即前端要求用户重新输密码 → Gateway 重新签发短 token），handler 校验该短 token 后允许 reveal SK
- 审计日志：reset / reveal / revoke 三个事件 INFO 级别记录

## Impact

- 影响 spec：`agent-platform` ADDED Requirements（凭证生成细节、Nonce 防重放、二次验证流程、审计日志）
- 影响代码：
  - 新建 `internal/agent/credentials/{bearer,aksk,hooks}.go`
  - 新建 `internal/agent/credentials/middleware.go`（VerifyBearer + VerifyHMAC，被 add-agent-external-api 使用）
  - 新建 `internal/gateway/handler/agent_credentials_handler.go`
  - 新建 `internal/store/pg/queries/agent_api_tokens.sql`
  - 修改 `add-agent-crud-lifecycle` 的 publish handler：在事务内调 `credentials.OnFirstPublish` 拿到 SK + 默认 Bearer，写入 response

## Dependencies

- `add-schema-agents`（agents.access_key / secret_key_encrypted / agent_api_tokens 表）
- `add-rbac-middleware`（RequireAgentRole）
- `add-crypto-and-jwt-utilities`（AES-256-GCM + HMAC-SHA256 工具 + base62 编码）
- `add-agent-crud-lifecycle`（publish 钩子集成）
- `bootstrap-postgres-and-redis`（Redis SET 防重放）

## Non-goals

- 不实现外部 API 端点（`/api/v1/*`，由 `add-agent-external-api`）
- 不实现 IM 渠道凭证（飞书 / 钉钉 / 企微，v0.2）
- 不实现 OAuth2.0 / OIDC 委托授权（外部第三方应用调用 Agent，v0.2）
- 不实现凭证使用统计 / 异常告警（仅基础 `last_used_at`，告警由 monitoring proposal 处理）
- 不实现"凭证强制轮转"策略（v0.2 可加 90 天提示）
- 不实现"凭证导出 / 备份"端点（用户应自行妥善保管首次显示）
