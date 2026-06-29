# Design Decisions

## Bearer vs AK/SK 双模并存

| 场景 | 推荐 |
|------|------|
| 内部脚本 / 测试 / 短期使用 | Bearer Token（简单） |
| 生产集成 / 长期使用 / 高安全 | AK/SK HMAC（防重放、防泄露） |
| 紧急吊销 | Bearer（DELETE 一行） |
| 凭证泄露排查 | AK/SK（HMAC 失败可追踪请求来源） |

平台同时支持两种，外部客户端按自身需求选择。

## Token 字符集与长度

| 部分 | 值 |
|------|------|
| Bearer 前缀 | `agt-`（agent token） |
| Bearer 主体 | base62（32 字节随机 → ~43 字符） |
| 总长 | 47 字符 |
| AK 前缀 | `AK-`（access key） |
| AK 主体 | hex（8 字节随机 → 16 字符） |
| 总长 | 19 字符 |
| SK | base62（32 字节随机 → ~43 字符） |

base62 比 hex 字符更密集（64 字节 vs 88 字节 hex 等长信息）、比 base64 更 URL 友好（无 `+/=`）。

`spec.md` 描述 "约 44 字符"——我们取 47 略长但仍方便复制。

## SK 加密策略

| 方案 | 取舍 |
|------|------|
| 与 `MODEL_ENCRYPTION_KEY` 共用密钥 | 简单，但旋转影响面大 |
| 独立 `AGENT_SK_ENCRYPTION_KEY` | 分域隔离，旋转互不影响 |

**v0.1 推荐配置**：开发环境共用 MODEL_ENCRYPTION_KEY；生产环境独立 AGENT_SK_ENCRYPTION_KEY。代码层面 `EncryptSK` 显式接受密钥参数，不写死。

## token_hash 索引策略

`agent_api_tokens.token_hash` 是 SHA-256 hex(64 字符) UNIQUE 索引。验证时 `WHERE token_hash=?` 单条命中，B-tree 索引 O(log n) 足够。

无需 salting（token 本身已 32 字节随机），无需 bcrypt（token 不是密码，验证频次高、用户记忆度不重要、暴力破解需先 SHA-256，与原 token 等效）。

## 异步 last_used_at

每次 Bearer 验证都 UPDATE 会让 hot Agent 的写放大严重。优化：

```go
// pseudo
queue.Push(tokenID, time.Now())  // in-memory
go func() {
    ticker := time.NewTicker(5 * time.Second)
    for range ticker.C {
        batch := queue.Drain()
        UPDATE agent_api_tokens SET last_used_at = $now WHERE id IN ($batch)
    }
}()
```

5 秒延迟可接受（last_used_at 不是关键路径）。Worker 进程退出时丢失 5 秒内未刷盘的更新，影响极小。

## 二次验证设计

reveal SK 是高风险操作，必须二次校验：

| 方案 | 取舍 |
|------|------|
| 重新输入密码 | OIDC 用户没有密码 |
| OIDC `prompt=login` 强制重登 | 中断流程，但最安全 |
| TOTP | 需要先 enroll，v0.1 没基础设施 |
| 短期 verification_token | 介于"重登"和"无验证"之间 |

**v0.1 采纳**：基于 verification_token 的轻量方案：

1. 前端引导用户点击「显示 SK」时，发起 OIDC 重定向 `prompt=login`
2. OIDC 回调后 Gateway 颁发短 token（5 分钟），存 Redis `verify:{user_id}:{token}`
3. reveal SK 时 body 携带此 token，Gateway 校验 + 删除（一次性）

不实现：TOTP / WebAuthn / 邮箱链接（v0.2 评估）。

## HMAC 签名规则

签名公式：

```
canonical = body + "\n" + timestamp + "\n" + nonce
signature = HMAC-SHA256(canonical, SK)
expected = base64.StdEncoding.EncodeToString(signature)
```

字段说明：

| 字段 | 来源 | 说明 |
|------|------|------|
| body | HTTP body raw bytes | 完整请求体 |
| timestamp | header X-Timestamp | Unix 秒 |
| nonce | header X-Nonce | UUID 或随机字符串 |
| SK | DB 解密 | base62 字符串作为 HMAC key |

不引入复杂的 AWS SigV4 / S3 风格（headers 排序、URL 编码、CanonicalRequest 等）——简单方案在生产已足够，v0.1 不卷复杂度。

## Nonce 实现

Redis SET key `nonce:{agent_id}:{nonce}` value `1` 选项 `NX EX 300`：

- `NX`：仅当不存在时写入
- `EX 300`：5 分钟过期
- 返回值：`OK` 或 `nil`，`nil` 表示已存在 → 401 nonce_reused

按 agent_id 分桶避免不同 Agent 的 nonce 冲突 + 加速过期清理。

## 时间戳偏移容忍

`abs(X-Timestamp - server_time) <= 300s` (5 分钟)：

- 太严（如 60s）会让网络抖动 / NTP 漂移频繁触发 401
- 太松（如 1 小时）会扩大重放窗口

5 分钟是 AWS / 飞书等都用的工业标准。

## 吊销 vs 删除

Bearer Token 的 DELETE 端点不物理删除，仅置 `revoked_at`：

- 保留审计：何时被谁吊销
- 同 token_hash 不会被复用（PG UNIQUE 约束）
- 30 天后由 cronjob 物理清理（Phase 10）

`agents.access_key` 重置时直接 UPDATE 覆盖：

- AK/SK 不存历史（一个 Agent 只有当前一对）
- 历史 SK 通过审计日志追踪

## 凭证认证优先级

Bearer 优先 HMAC：

- Bearer 验证更便宜（一次 SQL）
- HMAC 需要解密 SK + 计算 HMAC（CPU 开销大）
- 客户端通常只用一种（Authorization header 与 X-Signature 互斥）

若两者都带：忽略 HMAC，按 Bearer 处理。

## OnFirstPublish 事务边界

publish handler 调用：

```go
err := store.RunInTx(ctx, func(tx) error {
    tx.UpdateAgentStatus(agent_id, "published")
    if firstPublish {
        sk, bearer, err = credentials.OnFirstPublish(ctx, tx, agent_id)
        if err != nil { return err }
    }
    return nil
})
```

凭证生成与 status 更新在同一事务，避免 status=published 但凭证未生成的中间态。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| TOTP 库 (pquerna/otp) | v0.1 不做 |
| WebAuthn (duo-labs/webauthn) | v0.1 不做 |
| OAuth2.0 server (ory/fosite) | 外部委托授权 v0.2 |
| JWT for Bearer | Bearer 是不透明 token 更安全（吊销立即生效） |

## 进程装配归属

按 `openspec/ARCHITECTURE.md` 的拆分：

| 模块 | 装配在 | 用途 |
|------|--------|------|
| Bearer Token CRUD handler（`POST/GET/DELETE /api/agents/{name}/tokens[/:id]`）| **admin** | B 端管理，JWT + RBAC 鉴权 |
| AK/SK 管理 handler（`GET /access-key`、`POST /access-key/reveal\|reset`）| **admin** | 同上，含二次验证流程 |
| `POST /api/auth/verification-token` 辅助端点 | **admin** | OIDC 二次验证 |
| `Authenticator.AuthMiddleware()`（Bearer/HMAC 校验）| **gateway** | 外部 `/api/v1/*` 路由前置 |
| `credentials.OnFirstPublish` hook（publish 时签发 AK/SK + 默认 Bearer Token）| **admin** | 与 publish handler 同事务 |
| `internal/agent/credentials/aksk.go` 加密 / 解密 helper | admin + gateway 共享 | 同一份代码不同入口 |
| 异步 `last_used_at` 批量更新 goroutine | **gateway** | Authenticator 命中后异步更新 |

注意：admin 不需要 Authenticator（不接受 Bearer/HMAC），但需要 credentials helper 用于 OnFirstPublish 和 reveal/reset 流程。
