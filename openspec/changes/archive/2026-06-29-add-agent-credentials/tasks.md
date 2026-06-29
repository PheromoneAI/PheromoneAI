# Tasks

## 1. Bearer Token 生成

- [x] 1.1 `internal/agent/credentials/bearer.go`：
```go
type GeneratedToken struct {
    Token       string  // "agt-{base62}"，44 字符
    TokenHash   string  // SHA-256(token) hex
    TokenPrefix string  // 前 8 字符
}

func GenerateBearerToken() (*GeneratedToken, error)
```
- [x] 1.2 实现：
  - 32 字节 `crypto/rand`
  - base62 编码（用 crypto capability 中的 base62 工具）→ ~43 字符
  - 拼前缀 `agt-` → 47 字符（spec 写约 44，差不多）
  - SHA-256 hex 64 字符
  - prefix 取 token 前 8 字符
- [x] 1.3 校验：token 字符集 [A-Za-z0-9-]，长度精确

## 2. AK/SK 生成

- [x] 2.1 `internal/agent/credentials/aksk.go`：
```go
type GeneratedAKSK struct {
    AccessKey string  // "AK-{8字节 hex}"，19 字符
    SecretKey string  // 32 字节 base62 编码
}

func GenerateAKSK() (*GeneratedAKSK, error)
```
- [x] 2.2 实现：
  - AK：8 字节 hex → `AK-` + 16 字符 = 19 字符
  - SK：32 字节随机 → base62 → ~43 字符
- [x] 2.3 加密 SK：复用 `add-model-management` 的 EncryptAPIKey / DecryptAPIKey（同一 `MODEL_ENCRYPTION_KEY` 或单独 `AGENT_SK_ENCRYPTION_KEY`，开发期共用、生产期分开建议见 design）

## 3. OnFirstPublish hook

- [x] 3.1 `internal/agent/credentials/hooks.go`：
```go
func OnFirstPublish(ctx, tx, agentID) (sk string, bearer string, err error)
```
- [x] 3.2 实现：
  - 调 GenerateAKSK + 写 agents.access_key + agents.secret_key_encrypted
  - 调 GenerateBearerToken + 写 agent_api_tokens (name="default", scopes=null, expires_at=null)
  - 返回 SK 明文 + Bearer 明文（仅本次响应使用）
- [x] 3.3 被 `add-agent-crud-lifecycle` 的 publish handler 调用（事务内）

## 4. Bearer Token Handler

- [x] 4.1 `POST /api/agents/{name}/tokens`：
  - 中间件：`RequireAgentRole("admin")`
  - body `{name (必填), scopes? (默认 null=全部), expires_at? (ISO8601, 默认 null=永不过期)}`
  - 生成 token → 写 agent_api_tokens
  - 响应一次性返回完整 token + `display_once: true` + 警告语
- [x] 4.2 `GET /api/agents/{name}/tokens`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 返回数组 `[{id, name, token_prefix, scopes, created_at, last_used_at, expires_at, revoked_at}]`
  - 不返回 token 完整值 / token_hash
- [x] 4.3 `DELETE /api/agents/{name}/tokens/{id}`：
  - 中间件：`RequireAgentRole("admin")`
  - UPDATE agent_api_tokens SET revoked_at = NOW() WHERE id = ?
  - 不物理删除（保留审计用）
  - 写 `slog.Info("token_revoked", ...)`

## 5. AK/SK Handler

- [x] 5.1 `GET /api/agents/{name}/access-key`：
  - 中间件：`RequireAgentRole("admin")`
  - 返回 `{access_key, has_secret: bool, created_at, last_rotated_at?}`
  - SHALL NOT 返回 SK
- [x] 5.2 `POST /api/agents/{name}/access-key/reveal`：
  - 中间件：`RequireAgentRole("admin")`
  - body `{verification_token: "vt-..."}` — v0.1 接受一种二次验证 token
  - 校验 verification_token：在 Redis 中存在 + 5 分钟内有效 + 关联当前 user_id
  - 通过 → 解密 secret_key_encrypted 返回完整 SK
  - 失败 → 401 `verification_required`
  - 写 `slog.Info("sk_revealed", agent_id, user_id, ip, ua)`
- [x] 5.3 `POST /api/auth/verification-token`（辅助端点）：
  - 中间件：登录即可
  - body `{password}` — 用户重新输入密码（或 OIDC 提示重新登录）
  - 校验通过 → 生成 verification_token，存 Redis `verify:{user_id}:{token}` 5 分钟
  - 返回 `{verification_token}`
  - 实际密码校验在 v0.1 借助 OIDC：调用方需提供最近 1 分钟内重新签发的 JWT（OIDC 重定向 prompt=login）；本端点为前端封装一层
- [x] 5.4 `POST /api/agents/{name}/access-key/reset`：
  - 中间件：`RequireAgentRole("admin")`
  - 生成新 AK/SK → UPDATE
  - `last_rotated_at = NOW()`
  - 响应一次性返回新 SK + `display_once: true`
  - 写 `slog.Warn("aksk_reset", agent_id, user_id, ip)` (WARN 级别以便告警监控)

## 6. 外部认证中间件

- [x] 6.1 `internal/agent/credentials/middleware.go`：
```go
type Authenticator struct { store Store; redis *redis.Client }

func (a *Authenticator) VerifyBearer(ctx, token) (agentID, scopes, error)
func (a *Authenticator) VerifyHMAC(ctx, ak, ts, nonce, sig, body) (agentID, error)
func (a *Authenticator) AuthMiddleware() gin.HandlerFunc
```
- [x] 6.2 `AuthMiddleware` 流程：
  1. 优先 Bearer：header `Authorization: Bearer agt-xxx`
     - SHA-256(token) → SELECT agent_api_tokens WHERE token_hash=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())
     - 命中 → set ctx, 异步更新 last_used_at
  2. 回落 HMAC：header `X-Agent-Id`, `X-Timestamp`, `X-Nonce`, `X-Signature`
     - 校验时间戳 ≤ 5 分钟差
     - 校验 nonce 未在 Redis 中（防重放）
     - 解密 SK → HMAC-SHA256(body + timestamp + nonce, SK) base64 == X-Signature
     - 通过 → set ctx, SET Redis nonce 5 分钟
  3. 都不通过 → 401 `unauthorized`
- [x] 6.3 校验 URL 中 `agent_id` 与 token / AK 的 agent_id 一致，否则 403 `agent_mismatch`

## 7. Nonce 防重放

- [x] 7.1 Redis key 形如 `nonce:{agent_id}:{nonce}` → SET NX EX 300
- [x] 7.2 已存在 → 重复请求 → 401 `nonce_reused`
- [x] 7.3 写成功 → 放行

## 8. 错误码

- [x] 8.1 错误码：
  - `unauthorized` (401)
  - `signature_invalid` (401)
  - `nonce_reused` (401)
  - `timestamp_drift` (401)
  - `verification_required` (401)
  - `agent_mismatch` (403)
  - `agent_disabled` (403) — Agent status ≠ published
  - `token_not_found` (404)

## 9. last_used_at 异步更新

- [x] 9.1 Bearer 命中后用 goroutine + sync.Map 去重 + 5s 批量 UPDATE
- [x] 9.2 不阻塞主路径（性能）

## 10. 测试

- [x] 10.1 `bearer_test.go`：生成 → 入库 → 验证 → 吊销
- [x] 10.2 `aksk_test.go`：生成 → 加密 → 解密 → HMAC 签名 → 验证
- [x] 10.3 `middleware_test.go`：
  - Bearer 命中
  - Bearer 已 revoke 401
  - HMAC 通过
  - HMAC 时间戳偏移 401
  - HMAC nonce 重复 401
  - HMAC 签名错 401
- [x] 10.4 `aksk_reveal_test.go`：
  - 无 verification_token 401
  - verification_token 已过期 401
  - 通过流程返回 SK

## 11. 集成测试

- [x] 11.1 testcontainers PG + Redis：
  - 完整 publish → 拿到 SK + Bearer
  - 用 SK 签名 → 中间件验证通过
  - 重置 SK → 旧 SK 立即失效

## 12. 文档

- [x] 12.1 docs/api/auth.md：Bearer / HMAC 调用示例（含 Python / Go / curl）
- [x] 12.2 docs/operations.md：`AGENT_SK_ENCRYPTION_KEY` 配置
