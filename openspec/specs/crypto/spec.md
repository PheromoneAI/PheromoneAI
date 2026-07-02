# crypto Specification

## Purpose
TBD - created by archiving change add-crypto-and-jwt-utilities. Update Purpose after archive.
## Requirements
### Requirement: AES-256-GCM 加密

系统 SHALL 提供 `crypto.Cipher` 类型封装 AES-256-GCM 加密/解密，密钥固定 32 字节，每次加密生成新 nonce，ciphertext 格式 `base64(nonce || ciphertext || auth_tag)`。

#### Scenario: 往返加解密

- **WHEN** 调用 `Encrypt([]byte("api-key-xxx"))`
- **THEN** 返回 base64 字符串
- **AND** 调用 `Decrypt(ciphertext)` 返回原始字节
- **AND** 同一明文两次 Encrypt 产生不同 ciphertext（因 nonce 随机）

#### Scenario: 密钥长度校验

- **WHEN** `NewCipher(key)`，key 长度不为 32 字节
- **THEN** 返回 error `invalid key size: must be 32 bytes`

#### Scenario: 篡改检测

- **WHEN** Decrypt 一段被改动一字节的 ciphertext
- **THEN** 返回 error `decryption failed: cipher: message authentication failed`

### Requirement: JWT 签发与解析

系统 SHALL 提供 `crypto.Signer` 类型用 HS256 算法签发/解析 JWT，标准 claims 含 `sub`/`iat`/`exp`/`iss`/`aud`，扩展含 `user_id`/`agent_id`/`team_id`/`type`。

#### Scenario: 签发

- **WHEN** 调用 `signer.Sign(Claims{UserID: "u_xxx", Type: "access"}, 24*time.Hour)`
- **THEN** 返回 JWT 字符串
- **AND** payload 含 `sub` / `user_id` / `iat` / `exp` / `iss=pheromoneai` / `aud=pheromoneai-web` / `type=access`

#### Scenario: 解析合法 token

- **WHEN** Parse 一个有效 token
- **THEN** 返回 `*Claims`，字段值与签发时一致

#### Scenario: 解析过期 token

- **WHEN** Parse 一个 `exp` 已过的 token
- **THEN** 返回 error 包含 `token is expired`

#### Scenario: 拒绝 alg=none

- **WHEN** Parse 一个 `alg=none` 的伪造 token
- **THEN** 返回 error
- **AND** SHALL NOT 返回 claims

#### Scenario: 拒绝 alg 切换

- **WHEN** Parse 一个 `alg=RS256` 的 token（HS 密钥被当成 RS 公钥）
- **THEN** 返回 error `unexpected signing method`

### Requirement: HMAC 请求签名

系统 SHALL 提供 `crypto.SignRequest` 和 `VerifyRequest` 用于 AK/SK 调用场景的请求签名。

#### Scenario: 签名算法

- **WHEN** 调用 `SignRequest(sk, body, timestamp, nonce)`
- **THEN** 返回 `base64(HMAC-SHA256(sk, body || timestamp || nonce))`
- **AND** 串接顺序固定：body 在前，timestamp 在中，nonce 在末

#### Scenario: 验签

- **WHEN** 调用 `VerifyRequest(sk, body, ts, nonce, sig)`，sig 是同样参数的 SignRequest 结果
- **THEN** 返回 nil

#### Scenario: body 改动检测

- **WHEN** body 被改动一字节后调 Verify
- **THEN** 返回 error `signature mismatch`

#### Scenario: 常量时间比较

- **GIVEN** Verify 函数内部
- **THEN** SHALL 使用 `crypto/hmac.Equal` 比较签名（常量时间）
- **AND** SHALL NOT 用 `bytes.Equal`

### Requirement: 安全随机生成

系统 SHALL 提供基于 `crypto/rand` 的随机生成函数，禁止使用 `math/rand`。

#### Scenario: RandomBytes

- **WHEN** `RandomBytes(32)`
- **THEN** 返回 32 字节
- **AND** 100 次调用结果两两不同（概率上）

#### Scenario: RandomURLSafe

- **WHEN** `RandomURLSafe(32)`
- **THEN** 返回 base64-url 编码字符串（44 字符或自动 strip = padding）
- **AND** 不含 `+` `/` `=` 字符

#### Scenario: RandomTokenWithPrefix

- **WHEN** `RandomTokenWithPrefix("agt-", 24)`
- **THEN** 返回形如 `agt-{base62}` 的字符串
- **AND** prefix 后接 24 字节随机数据的 base62 编码

### Requirement: bcrypt 密码哈希

系统 SHALL 提供 `crypto.HashPassword` 和 `ComparePassword`，使用 bcrypt cost=12。

#### Scenario: 哈希与比对

- **WHEN** `HashPassword("plain")` 返回 hash
- **AND** `ComparePassword(hash, "plain")` 返回 nil
- **AND** `ComparePassword(hash, "wrong")` 返回 error

#### Scenario: 成本因子

- **GIVEN** HashPassword 实现
- **THEN** SHALL 使用 cost = 12

### Requirement: 配置与启动校验

系统 SHALL 通过 `CryptoConfig` 加载密钥配置，启动期严格校验长度与占位符。

#### Scenario: CryptoConfig 字段

- **GIVEN** `internal/config/CryptoConfig`
- **THEN** 至少含字段：
  - `EncryptionKey`：base64 编码的 32 字节
  - `JWTSecret`：>= 32 字符
  - `JWTIssuer`：默认 `"pheromoneai"`
  - `JWTAudience`：默认 `"pheromoneai-web"`
  - `JWTAccessTTL`：默认 24h

#### Scenario: 密钥校验失败

- **WHEN** `EncryptionKey` base64 解码后长度 != 32
- **THEN** `config.Validate` 返回 error
- **AND** 进程 exit(2)

#### Scenario: 生产占位符拒绝

- **WHEN** env=production 且密钥值是已知占位符（如 `"change-me"`, `"placeholder"`, `""`）
- **THEN** Validate 返回 error `production crypto key must not be placeholder`

### Requirement: 启动期实例化

系统 SHALL 在 binary 启动后立即用配置实例化 `Cipher` 和 `Signer`，失败则 exit。

#### Scenario: Gateway 启动

- **WHEN** cmd/gateway 加载配置
- **THEN** 调用 `cipher, _ := crypto.NewCipher(cfg.Crypto.EncryptionKey)`
- **AND** 调用 `signer := crypto.NewSigner(cfg.Crypto)`
- **AND** 二者依赖注入到后续 server / middleware

#### Scenario: 失败处理

- **WHEN** 任一实例化失败
- **THEN** log error + exit(2)
- **AND** 不开放任何端口

