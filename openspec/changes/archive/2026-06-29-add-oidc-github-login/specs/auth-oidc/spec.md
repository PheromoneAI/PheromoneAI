# Spec Delta: auth-oidc

## ADDED Requirements

### Requirement: GitHub OIDC 登录端点

系统 SHALL 实现 `GET /api/auth/github/start` 端点，生成 state 并重定向到 GitHub OAuth 授权页。

#### Scenario: 启动登录

- **WHEN** 用户访问 `GET /api/auth/github/start`
- **THEN** 生成 32 字节随机 state，URL-safe base64 编码
- **AND** 写入 HTTP-only cookie `_oidc_state`，属性：HttpOnly、Secure (prod)、SameSite=Lax、MaxAge=5min、Path=/
- **AND** 302 重定向到 `https://github.com/login/oauth/authorize?client_id=...&redirect_uri=...&scope=read:user user:email&state=<state>`

#### Scenario: 缺失 OIDC 配置

- **WHEN** 启动登录但 `cfg.Auth.OIDC.ClientID` 为空
- **THEN** 返回 500 `oidc_not_configured`

### Requirement: OAuth 回调处理

系统 SHALL 实现 `GET /api/auth/callback` 处理 GitHub 回调：校验 state、换 token、拿用户信息、绑定或创建用户、签发 JWT。

#### Scenario: 完整成功流程

- **WHEN** GitHub 回调 `/api/auth/callback?code=xxx&state=yyy`，且 cookie 中 state 与 query.state 一致
- **THEN** 依序：
  1. 用 code 调 GitHub token endpoint 换 access_token
  2. 用 access_token 调 `GET https://api.github.com/user` 获取用户
  3. 查 `user_identities` by (provider='github', subject=github_id_str)
  4. 命中或创建用户（含 Admin 绑定逻辑）
  5. UPDATE `users.last_login_at = NOW()`
  6. 签发 JWT，type=access，exp=24h
  7. 302 重定向 `{post_login_redirect_url}?token={jwt}`

#### Scenario: state mismatch

- **WHEN** cookie 中 state 与 query state 不一致
- **THEN** 返回 400 `state_mismatch`
- **AND** 清除 cookie

#### Scenario: state 缺失

- **WHEN** cookie `_oidc_state` 缺失或过期
- **THEN** 返回 400 `state_expired`

#### Scenario: GitHub 拒绝 code 交换

- **WHEN** GitHub 返回错误（code 无效 / 已使用）
- **THEN** 返回 401 `oauth_exchange_failed`
- **AND** 错误日志中脱敏（不输出 code 完整值）

### Requirement: 平台 Admin 首次绑定

系统 SHALL 在首次 GitHub OIDC 登录时，若 GitHub user ID 等于 `cfg.Auth.BootstrapAdminSubject`，自动将该身份绑定到预置的 `u_admin` 用户。

#### Scenario: Admin 首次登录

- **WHEN** 用户 GitHub 登录，user_identities 中无匹配
- **AND** github_id == `cfg.Auth.BootstrapAdminSubject`
- **AND** `users` 中存在 `user_id='u_admin'`，且 `u_admin` 没有任何 user_identity 绑定
- **THEN** INSERT `user_identities (user_id='u_admin', provider='github', subject=github_id, ...)`
- **AND** UPDATE `users.last_login_at`、`display_name`、`avatar_url`
- **AND** 签发 JWT 含 `user_id="u_admin"`

#### Scenario: Admin 已绑定 不重新绑定

- **WHEN** github_id == bootstrap_admin_subject
- **AND** `u_admin` 已有 user_identity（任意 provider）
- **THEN** 按普通用户首次登录处理（创建新 user）
- **AND** 不修改 u_admin 的绑定关系

### Requirement: 普通用户首次创建

系统 SHALL 在首次登录且非 Admin 时，创建新 user_id + user_identities 行。

#### Scenario: 新用户创建

- **WHEN** GitHub 登录但无 identity 命中，且不是 Admin
- **THEN** 生成 user_id `u_{8 字符 nanoid}`
- **AND** INSERT users (user_id, display_name=github.name 或 github.login, avatar_url=github.avatar_url, is_platform_admin=false)
- **AND** INSERT user_identities (user_id, provider='github', subject=github_id_str, display_name=github.login)

### Requirement: 当前用户端点

系统 SHALL 提供 `GET /api/auth/me` 返回当前登录用户信息（不含敏感字段）。

#### Scenario: 成功返回

- **WHEN** GET /api/auth/me 带合法 JWT
- **THEN** 返回 200，body 形如：
```json
{
  "user_id": "u_xxx",
  "display_name": "Zhang San",
  "avatar_url": "https://...",
  "is_platform_admin": false,
  "identities": [
    {"provider": "github", "subject": "12345", "display_name": "zhangsan"}
  ]
}
```

### Requirement: 退出登录

系统 SHALL 提供 `POST /api/auth/logout` 返回 204，服务端无操作（无状态 JWT）。

#### Scenario: 退出

- **WHEN** POST /api/auth/logout
- **THEN** 返回 204 No Content
- **AND** 服务端不维护 session 黑名单

### Requirement: 配置 schema

系统 SHALL 在 `AuthConfig` 提供 OIDC + state + bootstrap admin 配置字段，由 Validate 校验关键项。

#### Scenario: 配置字段

- **GIVEN** `AuthConfig`
- **THEN** 至少包含：
  - `OIDC.Provider`、`OIDC.ClientID`、`OIDC.ClientSecret`、`OIDC.RedirectURL`、`OIDC.Scopes`
  - `StateCookieName`（默认 `_oidc_state`）
  - `StateTTL`（默认 5m）
  - `PostLoginRedirectURL`（默认 `/auth/success`）
  - `BootstrapAdminSubject`（可空）

#### Scenario: 必填校验

- **WHEN** OIDC 启用但 ClientID/Secret/RedirectURL 任一为空
- **THEN** Validate 返回 error
- **AND** 进程 exit(2)

## MODIFIED Requirements

### Requirement: JWT 鉴权中间件

系统 SHALL 提供 `AuthMiddleware`，从 `Authorization: Bearer` 头解析 JWT，校验通过后注入 user_id 和 is_platform_admin 到 gin context。

#### Scenario: 合法 token 放行

- **WHEN** 请求带 `Authorization: Bearer <valid-jwt>`
- **THEN** 中间件 Parse 成功
- **AND** `c.Set("user_id", claims.UserID)`
- **AND** 查 users.is_platform_admin（带 60s 内存 cache）并 `c.Set("is_platform_admin", flag)`
- **AND** 调 `c.Next()`

#### Scenario: 缺失 Authorization 头

- **WHEN** 请求未带 `Authorization`
- **THEN** 中间件返回 401 `unauthorized`
- **AND** 调 `c.Abort()`

#### Scenario: 过期 token

- **WHEN** JWT exp 已过
- **THEN** 返回 401 `token_invalid`

#### Scenario: 签名错误

- **WHEN** JWT 签名无法用 `cfg.Crypto.JWTSecret` 校验
- **THEN** 返回 401 `token_invalid`
