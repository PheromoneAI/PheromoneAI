# Design Decisions

## OIDC 库：coreos/go-oidc + golang.org/x/oauth2

`coreos/go-oidc/v3` 是 OIDC discovery 和 ID Token 验证标准库。对 GitHub 特殊处理：
- GitHub 是 OAuth2 + UserInfo endpoint（不发 ID Token）
- 用 `oauth2.Config` 走 Authorization Code Flow，拿到 access_token 后调 `GET /user`
- 后续 provider（如真正的 OIDC：Google / Azure）才会用到 go-oidc 的 token verifier

代码上预留 `Provider` 接口便于扩展：
```go
type Provider interface {
    AuthCodeURL(state string) string
    ExchangeCode(ctx, code) (*oauth2.Token, error)
    FetchUserInfo(ctx, token) (*RemoteUser, error)
}
```

## State 防 CSRF

授权流程：
1. start → 生成 random state，写 cookie `_oidc_state` (HttpOnly, Secure, SameSite=Lax, MaxAge=5min)
2. 重定向 GitHub 时 query 带 state
3. callback 验证 cookie.state == query.state
4. 任一不一致 → 400

防的是攻击者诱使受害者点击假回调 URL（让其绑定攻击者的 GitHub 账号）。

## 平台 Admin 首次绑定

预置 `u_admin` 用户存在（schema-identity-org seed），但无 user_identities。首次部署部署者通过 GitHub OIDC 登录：
- 查不到 (provider=github, subject=<their-github-id>)
- 检查 subject == `cfg.Auth.BootstrapAdminSubject`
- 命中 → 绑到 u_admin，提升为 platform admin
- 否则创建新 user

`BootstrapAdminSubject` 通过环境变量配置（部署者填自己的 GitHub user ID）。**v0.1 安全保证**：一旦 u_admin 已绑定 identity（user_identities 中存在 user_id=u_admin），不再允许重新绑定（防止 Admin 配置被滥用）。

## redirect_url 白名单

OIDC `redirect_url` 必须与 GitHub 后台配置完全一致：
- 生产：`https://pheromoneai.example.com/api/auth/callback`
- 开发：`http://localhost:8001/api/auth/callback`

前端登录成功跳转用独立 `post_login_redirect_url`（如 `/auth/success`），通过 URL 拼 token。**不推荐** 把 token 拼在浏览器历史里（可能被记录），但 v0.1 简化处理；v0.2 可改用 cookie 派发。

## 是否将 JWT 放 cookie

| 方案 | 优点 | 缺点 |
|------|------|------|
| 前端 localStorage | 实现简单，前后端解耦 | 易受 XSS |
| HttpOnly Cookie | 抗 XSS | CSRF 需要额外防护 |

**选 localStorage**（v0.1）：
- 前端 SPA 可控（CSP 严格）
- 简化跨域调试
- v0.2 可切 cookie + CSRF token

## GitHub 用户 ID 字符串化

GitHub user ID 是 int64（如 `12345`），但 `user_identities.subject` 是 VARCHAR(256)。**统一存字符串**，避免不同 provider 的类型混乱（如手机号是字符串）。

## last_login_at 更新

每次登录成功 update `users.last_login_at = NOW()`。**异步 update** 还是同步？
- 同步：登录流程多一次 UPDATE，但保证状态最新
- 异步：goroutine fire-and-forget，登录响应更快

**选同步**：DB 写延迟可忽略（单行 UPDATE 主键 < 1ms），代码更简单。

## display_name / avatar_url 同步策略

每次登录都更新（GitHub 上改了名字应该反映到 pheromoneai）。但用户可能在 pheromoneai 手工改了 display_name → 这种情况怎么办？

v0.1 不允许用户手工改 display_name（只读 GitHub），简化逻辑。v0.2 引入用户档案编辑后，把 display_name 拆成 `oidc_display_name` 和 `display_name`，登录只更新前者。

## /api/auth/me 缓存策略

每次调用都查 DB：
- `users` 单表主键查询，~1ms，可接受
- 不引入 Redis 缓存（避免一致性问题，且频率不高）

如果未来 me 端点 QPS 高（如前端每个页面都调），再加 Redis 60s TTL 缓存。

## 退出登录

`POST /api/auth/logout`：
- 服务端无操作，返回 204
- 前端清 localStorage 中的 JWT
- 服务端不维护 token 黑名单（无状态 JWT 的代价）
- 紧急吊销场景（如密钥泄露）：旋转 JWT_SECRET 重启服务（所有 token 一次性失效）

## 调试便利

GitHub OAuth App 的 callback URL 不允许 localhost 通配（只允许具体）。本地开发方式：
- 配置 `http://localhost:8001/api/auth/callback` 到 dev OAuth App
- 或用 ngrok 把本地映射到公网域名

文档需要清晰说明。
