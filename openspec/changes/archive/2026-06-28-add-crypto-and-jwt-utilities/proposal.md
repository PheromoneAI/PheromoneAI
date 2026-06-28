# Change: 加密与 JWT 工具库

## Why

多个模块（model-management 的 API Key 加密、agent-credentials 的 SK 加密、auth-oidc 的 JWT、a2a-protocol 的 service token、async-callback 的 ref_token、agent-credentials 的 HMAC 验签）共享同一套加密 / JWT 工具。**先抽公共库，避免各模块重复实现导致密钥管理混乱。**

## What Changes

- 新增能力 `crypto`：AES-256-GCM + JWT + HMAC + 安全随机生成
- 新建 `internal/crypto/`：
  - `aes_gcm.go`：AES-256-GCM Encrypt/Decrypt（密钥 32 字节）
  - `jwt.go`：HS256 签发/解析 + 标准 claims（sub/iat/exp/iss/aud）
  - `hmac.go`：HMAC-SHA256 签名/验签（用于 AK/SK 调用）
  - `rand.go`：URL-safe 随机串生成（token、access_key、share_token）
  - `password.go`：bcrypt 密码哈希（仅用于 share_links 密码保护）
- 密钥来源：env vars `MODEL_ENCRYPTION_KEY` / `JWT_SECRET`，启动期校验
- 暴露最小 API，所有底层 crypto 调用走本包

## Impact

- 影响 spec：新增 `crypto`
- 影响代码：
  - 新建 `internal/crypto/` 包（5 个文件 + tests）
  - 修改 `internal/config/config.go`：扩展 `CryptoConfig`
  - 修改 binary 入口：启动期校验密钥
- 影响后续 proposal：所有需要加密 / JWT / HMAC 的模块直接 import

## Dependencies

- `bootstrap-go-monorepo`
- `bootstrap-config-and-logging`

## Non-goals

- 不实现 KMS / Vault 接入（v0.1 用 env vars，v0.2 可加 KMS adapter）
- 不实现 RSA / ECDSA（v0.1 全用对称密码学）
- 不实现密钥轮换（v0.1 重新部署解决）
