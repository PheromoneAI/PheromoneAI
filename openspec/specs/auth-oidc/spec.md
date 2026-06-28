# auth-oidc Specification

## Purpose

为 agentmesh **B 端平台用户**（Web 后台的运营/开发者）提供基于 OIDC（GitHub 优先）的统一登录、JWT 鉴权和 RBAC 权限控制；为 **C 端终端用户**（通过 IM 渠道与 Agent 对话的人）提供跨来源身份映射。B 端与 C 端身份严格分离、不互通。

详细背景见 `docs/design/03-oidc-authentication.md`。

## Requirements

### Requirement: B 端用户主表

系统 SHALL 使用 `users` 表存储 B 端平台用户的业务身份，作为所有依赖 `user_id` 的业务表（teams、agents、agent_members、...）的外键来源。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| user_id | VARCHAR(64) | 是 | 内部统一标识，主键，如 `u_xxx` |
| display_name | VARCHAR(128) | 否 | 显示名 |
| avatar_url | VARCHAR(512) | 否 | 头像 URL |
| is_platform_admin | BOOLEAN | 是 | 平台管理员标记，默认 FALSE |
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
- **AND** 同时在 `user_identities` 表插入对应身份行

---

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
- **AND** 重定向到 `https://github.com/login/oauth/authorize?client_id=...&redirect_uri=https://agentmesh.example.com/api/auth/callback&scope=read:user&state=<state>`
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

系统 SHALL 在所有受保护的 `/api/` 路由前置 JWT 校验中间件，从 `Authorization: Bearer <jwt>` 头中提取并验证 token。

#### Scenario: 合法 JWT 通过

- **WHEN** 请求带 `Authorization: Bearer <valid-jwt>`
- **THEN** 中间件校验签名和 `exp` 通过
- **AND** 将 `user_id` 写入请求 context（`c.Set("user_id", claims.UserID)`）
- **AND** 调用 `c.Next()` 放行

#### Scenario: 缺失 JWT

- **WHEN** 请求未带 `Authorization` 头或不以 `Bearer ` 开头
- **THEN** 中间件返回 `401 Unauthorized`，响应体 `{"error":"unauthorized"}`
- **AND** 中止后续处理

#### Scenario: JWT 过期或签名错误

- **WHEN** JWT 的 `exp` 已过、或签名无法用平台密钥验证
- **THEN** 中间件返回 `401 Unauthorized`，错误码 `token_invalid`
- **AND** 前端收到 401 后跳转 `/login` 重新登录

#### Scenario: 平台管理员标识

- **WHEN** 中间件解析 JWT 通过后
- **THEN** 中间件 SHALL 查询 `users.is_platform_admin`
- **AND** 将结果写入 context（`c.Set("is_platform_admin", flag)`）
- **AND** 下游 handler 可据此跳过部分 RBAC 检查（平台 Admin 视图）

---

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
  - `iss`：`agentmesh`
  - `aud`：可选，默认 `agentmesh-web`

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
