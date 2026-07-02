# Design Decisions

## 加密算法：AES-256-GCM

- AES-256：业界标准对称加密
- GCM 模式：自带 authentication tag（防篡改），同时加密和认证
- 不用 CBC：需要 PKCS7 padding + 单独 HMAC，复杂且历史上有 padding oracle 漏洞
- 不用 ChaCha20-Poly1305：性能差异小，团队对 AES 熟悉度高

## JWT 算法：HS256

- HS256（HMAC-SHA256）：对称密钥，部署简单
- 不用 RS256/ES256：需要公私钥对，CA 管理复杂；pheromoneai 单组织部署不需要分布式信任
- **代码强制只接受 HS256**：拒绝 `alg=none` 攻击和 `alg` 切换攻击
- 主版本升级时若需要切到 ECDSA，扩展 `Signer` 接口即可

## JWT 库选型

| 库 | 维护 | API |
|----|------|-----|
| `golang-jwt/jwt/v5` | ⭐ 主流 | 直观 |
| `lestrrat-go/jwx/v2` | 活跃 | 复杂（功能强但 v0.1 用不上 JWE/JWS 扩展） |

**选 `golang-jwt/jwt/v5`**：API 简单，社区使用率高。

## 密钥管理：v0.1 用 env vars

```
PHEROMONEAI_CRYPTO_ENCRYPTION_KEY=base64(32 bytes)
PHEROMONEAI_CRYPTO_JWT_SECRET=>=32 chars
```

- K8s Secret 注入（通过 `valueFrom.secretKeyRef`）
- 不存配置文件、不入镜像、不打日志
- v0.2 可接 HashiCorp Vault / KMS（实现 `KeyProvider` 接口）

## EncryptionKey vs JWTSecret 分离

两套独立密钥：
- EncryptionKey：业务数据加密（API Key、SK、share_link password 等）
- JWTSecret：token 签名

**理由**：泄露一个不影响另一个。JWT secret 即使泄露也只能伪造 token，但业务数据加密保持安全（攻击者拿不到数据库密文也无害）。

## 密码哈希：bcrypt

- 仅用于 `eval_share_links.password_hash` 等少量场景（可选密码保护）
- bcrypt 自带 salt 和 work factor
- cost=12（~250ms），与业界推荐一致
- 不用 argon2id（更现代但库 less mainstream，性能复杂度过高）

## 随机生成

`crypto/rand` 是 CSPRNG，所有 token / nonce / salt 必须用它。**绝不用 `math/rand`**（可预测）。

随机长度选择：
- 标准 token：32 字节随机 → URL-safe base64 = 43 字符
- access_key：8 字节 = 16 hex 字符（短，可读）
- share_token：32 字节
- nonce（GCM）：12 字节（GCM 标准）

## HMAC 签名规则

`HMAC-SHA256(secretKey, body || timestamp || nonce)`：
- body 是请求 JSON 完整原文（不是 hash）
- timestamp 是 Unix 秒，5 分钟有效期
- nonce 防重放（Redis SET 5 分钟去重）

签名前后串接顺序固定，文档化签名算法（外部接入方需要按此实现）。

## 防 Timing Attack

- HMAC verify 用 `crypto/hmac.Equal`（常量时间比较）
- 比较 token_hash 时也用 `subtle.ConstantTimeCompare`

## 启动期校验严格度

```go
if env == "production" {
    if encryptionKey == placeholder { exit(2, "...") }
    if jwtSecret == placeholder    { exit(2, "...") }
}
```

dev 环境允许默认占位（方便开发），prod 强制非占位。

## 不引入 OAuth2 库

`golang-jwt` 已够。第三方 OAuth2 库（如 `golang.org/x/oauth2`）专为 client 端设计，pheromoneai 是 OIDC consumer，由 oidc-github-login proposal 在需要时引入对应库（如 `coreos/go-oidc`）。
