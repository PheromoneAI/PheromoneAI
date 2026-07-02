## MODIFIED Requirements

### Requirement: 平台 Admin 跨 Team 端点

系统 SHALL 提供平台级 Admin 端点用于跨 Team 治理与平台用户/能力管理，路由前置 `RequirePlatformAdmin`。`/api/admin/*` 下所有端点 SHALL 仅放行 `is_platform_admin=TRUE` 的用户。

#### Scenario: 列出全平台 Team

- **WHEN** 平台 Admin GET `/api/admin/teams?q=keyword&page=1&page_size=20`
- **THEN** 不经过 `team_members` 过滤，返回全平台未软删 Team
- **AND** 支持 `?include_deleted=true` 含软删 Team
- **AND** 返回结构含 `total`、`items`、`page`、`page_size`

#### Scenario: 指派新 Owner 处理离职

- **WHEN** 平台 Admin POST `/api/admin/teams/{tid}/owner` 提交 `{user_id}`
- **THEN** 在事务内：
  1. 检查目标用户存在 `users` 表
  2. 若目标已在 `team_members` 则 UPDATE role='owner'，否则 INSERT
  3. 调用 `rbac.Invalidate(team_id, user_id)`
- **AND** 返回 200，body 含新 Owner 信息
- **AND** 写一条 `slog.Warn("admin_appointed_owner", team_id, target_user_id, operator_user_id)` 审计日志

#### Scenario: 非 Admin 拒绝

- **WHEN** 普通用户访问 `/api/admin/*`
- **THEN** RBAC 中间件 `RequirePlatformAdmin` 返回 403 `platform_admin_required`

## ADDED Requirements

### Requirement: 平台 Admin 用户管理端点

系统 SHALL 在 `/api/admin/users`（`RequirePlatformAdmin`）提供用户列表、授予/撤销 platform admin、封禁、软删能力。系统 SHALL 禁止自损操作（对当前认证用户自身执行删除/封禁/撤销 admin）。

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/admin/users` | 用户列表（user_id/username/display_name/is_platform_admin/is_banned/created_at/team 数） |
| PATCH | `/api/admin/users/:uid` | 授予/撤销 platform admin（body `{is_platform_admin: bool}`） |
| POST | `/api/admin/users/:uid/ban` | 封禁（body `{reason?}`），`is_banned=TRUE`/`banned_at`/`banned_reason` |
| DELETE | `/api/admin/users/:uid` | 软删（`deleted_at=now`） |

#### Scenario: 列出用户

- **WHEN** 平台 Admin GET `/api/admin/users`
- **THEN** 返回全平台未软删用户列表（`deleted_at IS NULL`）
- **AND** 支持 `?include_deleted=true` 含软删用户

#### Scenario: 授予/撤销 platform admin

- **WHEN** 平台 Admin PATCH `/api/admin/users/:uid`，body `{is_platform_admin: true}`
- **THEN** 更新 `users.is_platform_admin`
- **AND** 调用 `rbac.Invalidate` 失效该用户角色缓存

#### Scenario: 封禁用户

- **WHEN** 平台 Admin POST `/api/admin/users/:uid/ban`，body `{reason:"滥用上传"}`
- **THEN** 置 `is_banned=TRUE`、`banned_at=now`、`banned_reason`
- **AND** 该用户现有 JWT 立即失效（JWT 中间件拦截）

#### Scenario: 软删用户

- **WHEN** 平台 Admin DELETE `/api/admin/users/:uid`
- **THEN** 置 `deleted_at=now`（不级联删其创建的 team/skill/mcp/agent）
- **AND** 该用户此后不能登录、不出现在用户列表

#### Scenario: 禁止自损

- **WHEN** 平台 Admin 对自己（`:uid` == 当前认证 user_id）发起 ban / delete / 撤销 admin
- **THEN** 返回 403 `cannot_modify_self`

### Requirement: 封禁用户 JWT 拦截

系统 SHALL 在 JWT 认证中间件中检查 `is_banned` 与 `deleted_at`，封禁或软删用户的现有 JWT SHALL 立即失效。

#### Scenario: 封禁用户带 JWT 访问

- **WHEN** `is_banned=TRUE` 或 `deleted_at IS NOT NULL` 的用户携带 JWT 访问受保护端点
- **THEN** 中间件 SHALL 返回 403 `user_banned`
- **AND** SHALL NOT 继续后续 handler

#### Scenario: 登录拒绝封禁用户

- **WHEN** `is_banned=TRUE` 或 `deleted_at IS NOT NULL` 的用户尝试 `POST /api/auth/login` 或 OIDC 回调
- **THEN** 拒绝登录（密码登录返回 401 `invalid_credentials`，OIDC 回调拒绝建会话）
