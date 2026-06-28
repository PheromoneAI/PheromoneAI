# Tasks

## 1. 依赖与配置

- [ ] 1.1 `go get github.com/coreos/go-oidc/v3` 和 `golang.org/x/oauth2`
- [ ] 1.2 `internal/config/config.go` 扩展：
```go
type AuthConfig struct {
    OIDC                 OIDCConfig `mapstructure:"oidc"`
    StateCookieName      string     `mapstructure:"state_cookie_name"`   // "_oidc_state"
    StateTTL             time.Duration `mapstructure:"state_ttl"`         // 5m
    PostLoginRedirectURL string     `mapstructure:"post_login_redirect_url"` // /auth/success
    BootstrapAdminSubject string    `mapstructure:"bootstrap_admin_github_subject"`
}

type OIDCConfig struct {
    Provider     string   `mapstructure:"provider"`       // "github"
    ClientID     string   `mapstructure:"client_id"`
    ClientSecret string   `mapstructure:"client_secret"`  // env 注入
    RedirectURL  string   `mapstructure:"redirect_url"`
    Scopes       []string `mapstructure:"scopes"`         // ["read:user","user:email"]
}
```
- [ ] 1.3 Validate：ClientID/Secret/RedirectURL 必填（如启用 OIDC）

## 2. OIDC 客户端封装

- [ ] 2.1 `internal/auth/oidc.go`：
```go
type GithubProvider struct {
    config       *oauth2.Config
    userEndpoint string  // https://api.github.com/user
}

func NewGithubProvider(cfg OIDCConfig) *GithubProvider
func (p *GithubProvider) AuthCodeURL(state string) string
func (p *GithubProvider) ExchangeCode(ctx context.Context, code string) (*oauth2.Token, error)
func (p *GithubProvider) FetchUserInfo(ctx context.Context, token *oauth2.Token) (*GithubUser, error)

type GithubUser struct {
    ID        int64
    Login     string
    Name      string
    Email     string
    AvatarURL string
}
```
- [ ] 2.2 GitHub 严格说是 OAuth2 不是 OIDC（无 ID Token），手动调 `/user` 端点拿用户信息
- [ ] 2.3 注意：GitHub 用户 ID 是数字 → subject 转字符串存储

## 3. 用户存储与绑定

- [ ] 3.1 `internal/store/pg/queries/users.sql` 增加 sqlc 查询：
  - `FindUserByIdentity(provider, subject)` 
  - `CreateUser(user_id, display_name, avatar_url, is_platform_admin)`
  - `CreateIdentity(user_id, provider, subject, display_name)`
  - `UpdateLastLogin(user_id)`
  - `GetUserByID(user_id)`
- [ ] 3.2 `internal/auth/binding.go`：登录流程
```go
type Binder struct { store *userStore; bootstrapAdminSubject string }

func (b *Binder) BindOrCreate(ctx, githubUser) (User, error)
```
- [ ] 3.3 逻辑：
  - 查 user_identities by (provider="github", subject=githubID)
  - 命中 → 返回该 user
  - 未命中：
    - 检查 githubID == `bootstrapAdminSubject` → 绑定到预置 u_admin
    - 否则创建新 user_id `u_{8 位 nanoid}` + 插入 user_identities
  - 同时 update last_login_at + display_name + avatar_url

## 4. HTTP Handler

- [ ] 4.1 `internal/auth/handler.go`：
  - `GET /api/auth/github/start`：生成 state，存 cookie（HttpOnly, Secure, SameSite=Lax），重定向到 GitHub
  - `GET /api/auth/callback`：
    - 校验 state cookie 与 query 一致
    - exchange code → user info → bind → 签 JWT
    - 重定向 `{post_login_redirect}?token={jwt}`
  - `GET /api/auth/me`：从 JWT context 取 user_id，查表返回用户 + identities 列表
  - `POST /api/auth/logout`：204
- [ ] 4.2 错误响应：state 不一致 → 400 / GitHub 错误 → 401 / DB 失败 → 500

## 5. JWT 中间件

- [ ] 5.1 `internal/gateway/middleware/auth.go`：
```go
func AuthMiddleware(signer *crypto.Signer, store *userStore) gin.HandlerFunc {
    return func(c *gin.Context) {
        token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
        if token == "" {
            httperr.Respond(c, httperr.ErrUnauthorized)
            c.Abort()
            return
        }
        claims, err := signer.Parse(token)
        if err != nil { ... }
        c.Set("user_id", claims.UserID)
        c.Set("is_platform_admin", checkAdminFlag(store, claims.UserID))
        c.Next()
    }
}
```
- [ ] 5.2 `is_platform_admin` 缓存（避免每个请求查 DB），TTL 60s

## 6. 路由挂载

- [ ] 6.1 修改 `internal/gateway/router.go`：
  - `/api/auth/*` 不需要 AuthMiddleware（登录端点本身就是认证入口）
  - 其他 `/api/*` 路由后续 proposal 通过 `apiGroup.Use(AuthMiddleware(...))` 加上

## 7. 测试

- [ ] 7.1 `oidc_test.go`：mock GitHub API endpoint，覆盖：成功登录 / state mismatch / GitHub 拒绝 / 用户首次创建 / Admin 绑定
- [ ] 7.2 `auth_middleware_test.go`：缺 token 401 / 过期 401 / 合法通过 / Admin flag 注入

## 8. 文档

- [ ] 8.1 docs/operations.md：如何在 GitHub 创建 OAuth App + 配置 redirect URL
- [ ] 8.2 README：本地开发用 ngrok 或 ssr.local 绕过 GitHub callback localhost 限制
