# auth-oidc Specification

## Purpose

为 pheromoneai **B 端平台用户**（Web 后台的运营/开发者）提供基于 OIDC（GitHub 优先）的统一登录、JWT 鉴权和 RBAC 权限控制；为 **C 端终端用户**（通过 IM 渠道与 Agent 对话的人）提供跨来源身份映射。B 端与 C 端身份严格分离、不互通。

详细背景见 `docs/design/03-oidc-authentication.md`。
## Requirements
### Requirement: B 端用户主表

系统 SHALL 使用 `users` 表存储 B 端平台用户的业务身份，作为所有依赖 `user_id` 的业务表（teams、agents、agent_members、...）的外键来源。

系统 SHALL 支持**同一 user 多种登录方式**：`users` 表的 `username` 与 `password_hash` 均可空。GitHub OIDC 建号时两列为 NULL；用户设置用户名密码后，同一 user 即可同时通过 GitHub 与用户名密码登录，两条登录路径汇到同一 user、享有同样的 team 与权限。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| user_id | VARCHAR(64) | 是 | 内部统一标识，主键，如 `u_xxx` |
| display_name | VARCHAR(128) | 否 | 显示名 |
| avatar_url | VARCHAR(512) | 否 | 头像 URL |
| is_platform_admin | BOOLEAN | 是 | 平台管理员标记，默认 FALSE |
| username | VARCHAR(64) | 否 | 用户名密码登录标识；NULL 表示未启用密码登录。满足部分唯一约束 `WHERE username IS NOT NULL` |
| password_hash | VARCHAR(128) | 否 | bcrypt 密码哈希；NULL 表示未设置密码 |
| created_at | TIMESTAMPTZ | 是 | 创建时间，默认 NOW() |
| last_login_at | TIMESTAMPTZ | 否 | 最后登录时间 |

#### Scenario: 初始化平台管理员

- **WHEN** 系统首次部署运行 DB 迁移
- **THEN** 应在 `users` 表预置一条记录，`is_platform_admin = TRUE`
- **AND** 该用户的 GitHub 身份绑定关系预置在 `user_identities` 表
- **AND** 该管理员通过 GitHub OIDC 登录即获得平台 Admin 权限

#### Scenario: 创建普通用户

- **WHEN** 用户首次通过 OIDC 登录且 `user_identities` 中无匹配
- **THEN** 在 `users` 表插入新行，`user_id` 为新生成的 `u_{8 位随机串}`
- **AND** `is_platform_admin = FALSE`
- **AND** `display_name` 取自 OIDC 返回的 `name` 字段
- **AND** `username` 与 `password_hash` 为 NULL
- **AND** 同时在 `user_identities` 表插入对应身份行

#### Scenario: GitHub 用户设置密码后获得密码登录能力

- **WHEN** 一个 username/password_hash 均为 NULL 的 GitHub 用户通过 `PATCH /api/auth/me` 设置 username 与 password
- **THEN** 该 user 的 `username` 与 `password_hash` 被写入
- **AND** 该 user 此后既可 GitHub OIDC 登录，也可用户名密码登录
- **AND** 两种登录方式签发的 JWT 指向同一 user_id，享有同样的 team 与权限

### Requirement: B 端身份绑定表

系统 SHALL 使用 `user_identities` 表支持同一 `user_id` 绑定多个登录方式，登录时通过 `(provider, subject)` 查找对应用户。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| id | SERIAL | 是 | 自增主键 |
| user_id | VARCHAR(64) | 是 | 外键，REFERENCES users(user_id) ON DELETE CASCADE |
| provider | VARCHAR(32) | 是 | 登录来源：`github` / `phone` / `ldap` / `gitlab` / ... |
| subject | VARCHAR(256) | 是 | provider 内的唯一标识（如 GitHub user_id 数字串） |
| display_name | VARCHAR(128) | 否 | 该来源的显示名 |
| linked_at | TIMESTAMPTZ | 是 | 绑定时间，默认 NOW() |

约束：`UNIQUE (provider, subject)`，防止同一外部账号被多个内部用户绑定。

#### Scenario: 多登录方式绑定同一用户

- **WHEN** 用户 `u_admin` 已绑定 GitHub 账号 `(github, "12345")`
- **AND** 通过其他流程（如手机号验证）补绑手机号 `13800138000`
- **THEN** 在 `user_identities` 插入第二行 `(user_id="u_admin", provider="phone", subject="13800138000")`
- **AND** 后续无论用 GitHub 还是手机号登录都解析到同一 `user_id`

#### Scenario: 防止跨用户重复绑定

- **WHEN** 尝试将 GitHub `(github, "12345")` 绑定到另一个 `user_id`
- **AND** 该 `(provider, subject)` 已被其他用户绑定
- **THEN** 数据库唯一约束触发 23505 错误
- **AND** API 返回 `409 Conflict` 错误码 `identity_already_linked`

---

### Requirement: GitHub OIDC 登录流程

系统 SHALL 通过标准 OIDC Authorization Code Flow 完成 GitHub 登录，并签发 JWT 给前端。

#### Scenario: 用户首次登录成功

- **WHEN** 用户访问 `/login` 点击「GitHub 登录」
- **THEN** Gateway 生成 `state` 随机串存入 cookie（防 CSRF）
- **AND** 重定向到 `https://github.com/login/oauth/authorize?client_id=...&redirect_uri=https://pheromoneai.example.com/api/auth/callback&scope=read:user&state=<state>`
- **AND** 用户在 GitHub 授权后回调到 `/api/auth/callback?code=...&state=...`
- **AND** Gateway 校验 `state` 与 cookie 一致
- **AND** Gateway 用 `code` 调用 `https://github.com/login/oauth/access_token` 换取 `access_token`
- **AND** 用 `access_token` 调用 `https://api.github.com/user` 获取用户信息
- **AND** 在 `user_identities` 按 `(provider="github", subject=<github_id>)` 查找
- **AND** 未命中则创建新 `users` 行 + 插入 `user_identities` 行
- **AND** 命中则更新 `users.last_login_at = NOW()`
- **AND** 签发 JWT（`sub = user_id`、`exp = NOW() + 24h`、HS256 签名）
- **AND** 重定向前端 `/auth/success?token=<jwt>`

#### Scenario: state 参数被篡改

- **WHEN** 回调请求的 `state` 与 cookie 中存储的不一致
- **THEN** Gateway 拒绝该回调，返回 `400 Bad Request`，错误码 `state_mismatch`
- **AND** 不签发 JWT

#### Scenario: GitHub 返回错误

- **WHEN** 用 `code` 调用 GitHub Token 接口返回错误
- **THEN** Gateway 返回 `401 Unauthorized`，错误码 `oauth_exchange_failed`
- **AND** 错误信息脱敏后写入审计日志

---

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

### Requirement: C 端终端用户身份映射

系统 SHALL 使用 `user_mappings` 表为 C 端用户（通过 IM 渠道与 Agent 对话的终端用户）维护统一 `uid`，与 B 端 `user_id` 完全隔离。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| id | SERIAL | 是 | 自增主键 |
| uid | VARCHAR(64) | 是 | C 端统一内部用户标识 |
| source | VARCHAR(32) | 是 | 来源：`web` / `feishu` / `wechat` / `dingtalk` / `kafka` |
| source_user_id | VARCHAR(256) | 是 | 来源系统中的原始 ID |
| display_name | VARCHAR(128) | 否 | 来源显示名 |
| linked_at | TIMESTAMPTZ | 是 | 绑定时间，默认 NOW() |
| linked_by | VARCHAR(64) | 否 | 绑定方式：`user` / `admin` / `auto` |
| metadata | JSONB | 否 | 扩展元数据 |

约束：`UNIQUE (source, source_user_id)` 和 `UNIQUE (uid, source)`。

#### Scenario: C 端用户首次通过渠道访问

- **WHEN** IM 消息（如飞书）到达 Gateway 渠道入口
- **AND** 解析出 `(source="feishu", source_user_id="ou_xxx")`
- **AND** `user_mappings` 中无匹配行
- **THEN** Gateway 生成新 `uid`（`uid_{8 位随机串}`）
- **AND** 插入 `user_mappings` 行，`linked_by="auto"`
- **AND** 下游模块（memory、threads、approvals）全部使用此 `uid`

#### Scenario: B/C 端身份不互通

- **WHEN** 业务代码处理认证用户身份
- **THEN** B 端鉴权链路 SHALL 仅查 `users` + `user_identities`，输出 `user_id`
- **AND** C 端消息链路 SHALL 仅查 `user_mappings`，输出 `uid`
- **AND** `runs` 表同时持有 `user_id` 和 `uid` 字段，按调用源填充其中之一

---

### Requirement: RBAC 中间件

系统 SHALL 提供两个权限校验中间件 `RequireTeamRole` 和 `RequireAgentRole`，按 R2 产品模型的双层 RBAC 规则放行或拒绝请求。具体角色和权限矩阵详见 `team-rbac` spec。

#### Scenario: Team 级权限检查

- **WHEN** 请求路径含 `team_id`，且配置了 `RequireTeamRole("owner","admin")`
- **THEN** 中间件查询 `team_members` 表 `(team_id, user_id)`
- **AND** 命中且 `role` 在允许列表中则放行
- **AND** 否则返回 `403 Forbidden`，错误码 `team_role_denied`

#### Scenario: Agent 级权限叠加 Team Owner 短路

- **WHEN** 请求路径含 `agent_id`，配置了 `RequireAgentRole("admin","write")`
- **THEN** 中间件先检查请求用户是否为该 Agent 所属 Team 的 Owner
- **AND** 是 Team Owner 则直接放行（不需查 `agent_members`）
- **AND** 否则查 `agent_members(agent_id, user_id)`，按角色匹配
- **AND** 都不命中返回 `403 Forbidden`

---

### Requirement: JWT 签发与配置

系统 SHALL 使用 HS256 算法签发 JWT，密钥从环境变量或 config 文件加载，禁止使用默认密钥进入生产。

#### Scenario: JWT 标准 Claims

- **WHEN** 用户登录成功
- **THEN** 签发的 JWT payload 包含：
  - `sub`：`user_id`
  - `iat`：签发时间（秒）
  - `exp`：过期时间，默认 `iat + 86400`（24h）
  - `iss`：`pheromoneai`
  - `aud`：可选，默认 `pheromoneai-web`

#### Scenario: 密钥未配置时拒绝启动

- **WHEN** Gateway 启动时检测到 `JWT_SECRET` 环境变量为空或仍为默认占位
- **THEN** 进程退出码 2，日志 `slog.Error("JWT_SECRET not configured")`
- **AND** 不开放任何 HTTP 端口

---

### Requirement: 登录态前端契约

系统 SHALL 让前端通过统一 API 获取当前登录用户信息，避免直接解析 JWT。

#### Scenario: 获取当前用户

- **WHEN** 前端发起 `GET /api/auth/me` 携带有效 JWT
- **THEN** Gateway 返回 200，body 形如：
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

#### Scenario: 退出登录

- **WHEN** 前端发起 `POST /api/auth/logout`
- **THEN** Gateway 返回 204 No Content
- **AND** 前端清除本地存储的 JWT
- **AND** 服务端不维护 session 黑名单（JWT 无状态，依赖 `exp` 过期）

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

### Requirement: 用户名密码登录

系统 SHALL 提供 `POST /api/auth/login` 公开端点（不经过 JWT 中间件），允许已设置用户名密码的 user 通过用户名密码登录并签发 JWT。

#### Scenario: 登录成功

- **WHEN** POST /api/auth/login，body 为 `{ "username": "...", "password": "..." }`
- **AND** username 对应的 user 存在且 `password_hash` 非 NULL
- **AND** bcrypt 校验 password 与 password_hash 匹配
- **THEN** 返回 200，body 形如 `{ "token": "<jwt>" }`
- **AND** JWT 由现有 signer 签发，TTL 24h，与 GitHub OAuth 回调签发路径一致

#### Scenario: 登录失败统一返回 401

- **WHEN** POST /api/auth/login，但 username 不存在、或 password_hash 为 NULL、或密码不匹配
- **THEN** 返回 401，错误码 `invalid_credentials`
- **AND** 响应不区分上述三种失败原因，避免用户名枚举

#### Scenario: 请求字段缺失

- **WHEN** POST /api/auth/login 缺少 username 或 password 字段
- **THEN** 返回 400，错误码 `invalid_request`

### Requirement: 更新当前用户资料

系统 SHALL 提供 `PATCH /api/auth/me`（JWT 保护）端点，允许当前登录用户部分更新自己的 `username`、`password`、`display_name`、`avatar`。所有字段可选，部分 patch。`avatar` 接受空字符串（清除）、http(s) URL、或 `/api/uploads/` 开头的相对路径（由头像上传端点 `add-avatar-uploads` 引入），非空且不匹配则 400 `invalid_avatar_url`。

#### Scenario: 设置用户名与密码

- **WHEN** PATCH /api/auth/me 带合法 JWT，body 为 `{ "username": "zhangsan", "password": "secret" }`
- **THEN** 系统 SHALL 将 username 写入 `users.username`
- **AND** 将 password 经 bcrypt 哈希后写入 `users.password_hash`
- **AND** 返回 200，body 为更新后的用户信息（不含 password_hash）

#### Scenario: 用户名重复

- **WHEN** PATCH /api/auth/me 设置的 username 已被其他 user 占用
- **THEN** 返回 409，错误码 `username_taken`

#### Scenario: 修改显示名

- **WHEN** PATCH /api/auth/me body 为 `{ "display_name": "新名字" }`
- **THEN** 系统 SHALL 更新 `users.display_name`
- **AND** 返回 200，body 为更新后的用户信息

#### Scenario: 更新头像

- **WHEN** PATCH /api/auth/me 带合法 JWT，body 为 `{ "avatar": "/api/uploads/abc.png" }`
- **AND** avatar 为空、http(s) URL、或 `/api/uploads/` 开头相对路径
- **THEN** 系统 SHALL 更新 `users.avatar_url`
- **AND** 返回 200，body 为更新后的用户信息

#### Scenario: avatar 校验失败

- **WHEN** PATCH /api/auth/me 提交的 avatar 非空且既非 http(s) URL 也非 `/api/uploads/` 开头
- **THEN** 返回 400，错误码 `invalid_avatar_url`

#### Scenario: 未认证

- **WHEN** PATCH /api/auth/me 不带 JWT 或 JWT 无效
- **THEN** 返回 401

