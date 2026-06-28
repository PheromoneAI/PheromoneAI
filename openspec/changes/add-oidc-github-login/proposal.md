# Change: OIDC GitHub 登录与 JWT 认证

## Why

平台需要让用户登录。选择 GitHub OIDC 作为第一个 provider（参考需求规格书）。本 proposal 实现完整登录流程 + JWT 中间件 + `/api/auth/*` 端点 + 平台 Admin 首次登录绑定。后续 RBAC 中间件依赖此 proposal 提供的 user_id context。

## What Changes

- 新增能力 `auth-oidc`（前述 spec 已存在，本 change 是首个实现 ADDED）
- 选用 **`coreos/go-oidc/v3`** 解析 OIDC discovery + ID token
- 选用 **`golang.org/x/oauth2`** 处理 OAuth2 Authorization Code Flow
- 实现端点：
  - `GET /api/auth/github/start` 返回授权 URL + 设置 state cookie
  - `GET /api/auth/callback` 处理 code → 换 token → 查 / 创建用户 → 签发 JWT → 重定向前端
  - `GET /api/auth/me` 返回当前用户信息
  - `POST /api/auth/logout` 清前端 token（无状态退出）
- 实现 `internal/gateway/middleware/auth.go`：JWT 鉴权 + user_id 注入 context
- 平台 Admin 首次登录绑定：用 `bootstrap_admin_github_subject` 配置匹配
- 安全：state CSRF 防护、5 分钟有效期、callback 路径白名单

## Impact

- 影响 spec：`auth-oidc` ADDED Requirements（用 OpenSpec 的 ADDED 标记初始实现）
- 影响代码：
  - 新建 `internal/auth/oidc.go`：OIDC 客户端封装
  - 新建 `internal/auth/handler.go`：`/api/auth/*` handler
  - 新建 `internal/gateway/middleware/auth.go`：JWT 中间件
  - 新建 `internal/store/pg/queries/users.sql`：sqlc 查询
  - 修改 `internal/config/config.go`：扩展 `AuthConfig`、`OIDCConfig`
  - 修改 `internal/gateway/router.go`：挂载 auth handler

## Dependencies

- `add-crypto-and-jwt-utilities`（JWT 工具）
- `add-schema-identity-org`（users / user_identities 表）
- `bootstrap-http-server`（Gateway 框架）
- `add-rbac-middleware`（不依赖，但 RBAC 中间件依赖本 proposal 提供的 user_id context）

## Non-goals

- 不实现其他 provider（手机号 / LDAP 留 v0.x）
- 不实现 refresh token（v0.1 access token 24h 重新登录即可）
- 不实现登出黑名单（无状态 JWT，依赖 exp）
- 不实现绑定多 identity 的 UI（后续 web proposal 实现）
