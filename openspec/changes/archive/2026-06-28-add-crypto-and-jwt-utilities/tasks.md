# Tasks

## 1. 配置

- [x] 1.1 `internal/config/config.go` 扩展 `CryptoConfig`：
```go
type CryptoConfig struct {
    EncryptionKey    string `mapstructure:"encryption_key"`     // base64, 32 bytes
    JWTSecret        string `mapstructure:"jwt_secret"`         // >= 32 chars
    JWTIssuer        string `mapstructure:"jwt_issuer"`         // "pheromoneai"
    JWTAudience      string `mapstructure:"jwt_audience"`       // "pheromoneai-web"
    JWTAccessTTL     time.Duration `mapstructure:"jwt_access_ttl"`  // 24h
}
```
- [x] 1.2 Validate：EncryptionKey 解码后必须 = 32 字节；JWTSecret 长度 >= 32
- [x] 1.3 `default.yaml` 给空（必须 env 注入）

## 2. AES-256-GCM

- [x] 2.1 `internal/crypto/aes_gcm.go`：
```go
type Cipher struct { key []byte }

func NewCipher(key []byte) (*Cipher, error)         // key must be 32 bytes
func (c *Cipher) Encrypt(plaintext []byte) (string, error)  // base64(nonce|ciphertext|tag)
func (c *Cipher) Decrypt(b64Ciphertext string) ([]byte, error)
```
- [x] 2.2 每次 Encrypt 用 `crypto/rand` 生成新 nonce（12 字节）
- [x] 2.3 ciphertext 格式：`base64(nonce || ciphertext || auth_tag)`
- [x] 2.4 Decrypt 失败（auth tag 不匹配、长度错误）返回明确 error

## 3. JWT

- [x] 3.1 `go get github.com/golang-jwt/jwt/v5`
- [x] 3.2 `internal/crypto/jwt.go`：
```go
type Claims struct {
    jwt.RegisteredClaims
    UserID string `json:"user_id,omitempty"`
    AgentID string `json:"agent_id,omitempty"`      // service token 用
    TeamID  string `json:"team_id,omitempty"`
    Type    string `json:"type,omitempty"`           // "access" / "service" / "ref_token"
}

type Signer struct { secret []byte; issuer, audience string }

func NewSigner(cfg CryptoConfig) *Signer
func (s *Signer) Sign(claims Claims, ttl time.Duration) (string, error)
func (s *Signer) Parse(tokenStr string) (*Claims, error)
```
- [x] 3.3 强制算法 HS256（避免 alg=none 攻击）
- [x] 3.4 Parse 自动校验 exp / iss / aud

## 4. HMAC（AK/SK 验签）

- [x] 4.1 `internal/crypto/hmac.go`：
```go
func SignRequest(secretKey string, body []byte, timestamp, nonce string) string
func VerifyRequest(secretKey, body []byte, timestamp, nonce, signature string) error
```
- [x] 4.2 签名串 = `HMAC-SHA256(secretKey, body || timestamp || nonce)`，base64 编码
- [x] 4.3 Verify 用 `hmac.Equal` 防 timing attack

## 5. 安全随机

- [x] 5.1 `internal/crypto/rand.go`：
```go
func RandomBytes(n int) ([]byte, error)
func RandomURLSafe(n int) (string, error)         // n bytes → base64-url string
func RandomTokenWithPrefix(prefix string, byteLen int) (string, error)  // "agt-{base62}"
```
- [x] 5.2 全用 `crypto/rand`，禁用 `math/rand`

## 6. bcrypt 密码

- [x] 6.1 `go get golang.org/x/crypto/bcrypt`
- [x] 6.2 `internal/crypto/password.go`：
```go
func HashPassword(plain string) (string, error)
func ComparePassword(hashed, plain string) error
```
- [x] 6.3 cost = 12（约 250ms，适合不频繁的密码验证）

## 7. 启动校验

- [x] 7.1 `internal/config/validate.go` 增加：
  - `JWTSecret` 长度 >= 32
  - `EncryptionKey` base64 解码后 = 32 字节
  - 生产环境 (Env=production) SHALL NOT 使用占位符（如 `change-me-in-production`）
- [x] 7.2 cmd/gateway 和 cmd/worker 启动期实例化 `Cipher` 和 `Signer`，失败 exit(2)

## 8. 测试

- [x] 8.1 `aes_gcm_test.go`：encrypt-decrypt 往返 + 错误 key 解密失败 + 改一字节 ciphertext 解密失败
- [x] 8.2 `jwt_test.go`：sign-parse 往返 + exp 过期失败 + 算法切换失败（alg=none）
- [x] 8.3 `hmac_test.go`：sign-verify 往返 + body 改动失败
- [x] 8.4 `rand_test.go`：长度正确 + 100 次调用无重复
- [x] 8.5 `password_test.go`：hash-compare 往返

## 9. 文档

- [x] 9.1 docs/operations.md：密钥生成命令（`openssl rand -base64 32`）和 env vars 列表
- [x] 9.2 README：开发环境如何生成测试密钥
