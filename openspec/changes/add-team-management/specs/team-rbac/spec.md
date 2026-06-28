# Spec Delta: team-rbac

## ADDED Requirements

### Requirement: Team CRUD Handler 实现

系统 SHALL 在 Gateway 提供 Team CRUD HTTP handler，路由前置 RBAC 中间件，写操作在事务内同时维护 `teams` 与 `team_members` 表。

#### Scenario: 创建 Team 事务

- **WHEN** 已登录用户 POST `/api/teams` 提交合法 body
- **THEN** Gateway 生成 `team_id = "team-" + nanoid(8)`
- **AND** 在单一 PG 事务内执行 INSERT teams + INSERT team_members(owner)
- **AND** 任一步失败时整笔回滚，HTTP 返回 500 `internal_error`
- **AND** 成功时返回 201 + `TeamResponse`，含 `role: "owner"`

#### Scenario: 列出当前用户的 Team

- **WHEN** 已登录用户 GET `/api/teams`
- **THEN** Gateway 执行 JOIN 查询 `teams JOIN team_members ON team_id WHERE team_members.user_id = $1 AND teams.deleted_at IS NULL`
- **AND** 返回数组，每项含 `team_id`、`name`、`description`、`avatar`、`member_count`、`agent_count`、`role`、`created_at`
- **AND** 平台 Admin 仍按其 `team_members` 关系返回（不自动列全平台 Team）

#### Scenario: 删除 Team 前校验未软删的 Agent

- **WHEN** Team Owner 调用 `DELETE /api/teams/{tid}`
- **AND** 该 Team 下存在 `deleted_at IS NULL` 的 Agent
- **THEN** Gateway 返回 409，错误码 `team_has_agents`
- **AND** 响应 body 含 `agent_count` 字段提示用户先迁移或删除 Agent

#### Scenario: 删除 Team 软删除而非物理删除

- **WHEN** Team Owner 调用 `DELETE /api/teams/{tid}` 且该 Team 下无未软删 Agent
- **THEN** Gateway 更新 `teams.deleted_at = NOW()`
- **AND** 该 Team 立即在 `GET /api/teams` 中不可见
- **AND** Team 下 30 天后由 cronjob 物理清理（团队成员关联通过 ON DELETE CASCADE 自动清）
- **AND** 调用 `rbac.InvalidateTeam(team_id)` 让缓存立即失效

#### Scenario: 修改 Team 设置仅 Owner

- **WHEN** Team Admin（非 Owner）尝试 PATCH `/api/teams/{tid}`
- **THEN** RBAC 中间件 `RequireTeamRole("owner")` 返回 403 `team_role_denied`

### Requirement: Team 成员管理 Handler

系统 SHALL 提供 Team 成员管理 HTTP handler，权限边界遵循 `team-rbac` 矩阵，写操作完成后立即调用 `rbac.Invalidate` 让缓存失效。

#### Scenario: 添加 Team 成员

- **WHEN** Team Owner 或 Admin POST `/api/teams/{tid}/members` 提交 `{user_id, role}`
- **THEN** Gateway 校验目标 `user_id` 在 `users` 表存在，否则 404 `target_user_not_found`
- **AND** 目标已是 Team 成员时返回 409 `member_exists`
- **AND** Admin 调用方提交 `role="owner"` 时返回 403 `cannot_grant_owner`
- **AND** 成功时 INSERT team_members + 调用 `rbac.Invalidate(team_id, user_id)`
- **AND** 返回 201 + 新成员信息

#### Scenario: 改成员角色保护最后一个 Owner

- **WHEN** Team Owner 调用 `PATCH /api/teams/{tid}/members/{uid}`
- **AND** 目标当前是 owner 且新 `role != "owner"`
- **AND** `CountTeamOwners(tid) <= 1`
- **THEN** 返回 409，错误码 `last_owner`
- **AND** 不修改 DB

#### Scenario: 删除成员保护最后一个 Owner

- **WHEN** 任意有权用户调用 `DELETE /api/teams/{tid}/members/{uid}`
- **AND** 目标当前角色是 owner
- **AND** 该 Team 仅剩此一个 Owner
- **THEN** 返回 409，错误码 `last_owner`

#### Scenario: Admin 不可删除 Owner

- **WHEN** Team Admin 调用 `DELETE /api/teams/{tid}/members/{uid}`
- **AND** 目标当前角色是 owner
- **THEN** 返回 403，错误码 `cannot_remove_owner`

#### Scenario: 成员变更立即生效

- **WHEN** Team Owner 删除某成员 U
- **THEN** Gateway 完成 DELETE 后立即调用 `rbac.Invalidate(team_id, U)`
- **AND** U 后续访问该 Team 的任何端点立即返回 403（不等 30s TTL）

### Requirement: Onboarding 引导端点

系统 SHALL 提供 `GET /api/onboarding` 端点，返回当前用户是否已加入任何 Team，前端据此决定登录后跳转目标。

#### Scenario: 新用户无 Team

- **WHEN** 已登录用户 U 调用 `GET /api/onboarding`
- **AND** U 不在任何 Team 中
- **THEN** 返回 200，body `{has_team: false, team_count: 0, suggestion: "create_team"}`

#### Scenario: 已有 Team

- **WHEN** 已登录用户 U 调用 `GET /api/onboarding`
- **AND** U 至少属于一个 Team
- **THEN** 返回 200，body `{has_team: true, team_count: <n>, suggestion: "ready"}`

#### Scenario: 前端登录流程契约

- **GIVEN** 前端在 OIDC 回调成功后
- **WHEN** 调用 `/api/onboarding`
- **AND** `has_team === false`
- **THEN** 跳转 `/onboarding` 页（展示"创建 Team"+"等待邀请"两选项）
- **AND** `has_team === true` 时跳 `/teams` 列表页

### Requirement: 平台 Admin 跨 Team 端点

系统 SHALL 提供平台级 Admin 端点用于跨 Team 治理，路由前置 `RequirePlatformAdmin`。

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

- **WHEN** 普通用户访问 `/api/admin/teams`
- **THEN** RBAC 中间件 `RequirePlatformAdmin` 返回 403 `platform_admin_required`

### Requirement: Agent 列表壳端点

系统 SHALL 在 Team 详情下提供 Agent 列表端点路由占位，本 proposal 仅返回空分页结构，由 Phase 5 `add-agent-crud-lifecycle` 填充真实查询。

#### Scenario: 占位返回

- **WHEN** Team Member GET `/api/teams/{tid}/agents`
- **THEN** Gateway 经过 `RequireTeamRole("owner","admin","member")` 后返回 200
- **AND** body 结构 `{items: [], page: 1, page_size: 20, total: 0}`
- **AND** URL 路径、中间件、错误码契约稳定，Phase 5 替换为真实查询时前端无需改 URL

#### Scenario: 非成员访问拒绝

- **WHEN** 非 Team 成员访问 `/api/teams/{tid}/agents`
- **THEN** 返回 403 `team_role_denied`

### Requirement: 名称与字段校验

系统 SHALL 在 Team 创建 / 更新前校验 `name` 与 `avatar` 字段格式。

#### Scenario: name 非法

- **WHEN** 提交 `name` 为空、超过 128 字符、或包含 `unicode.IsControl` 字符
- **THEN** 返回 400，错误码 `invalid_team_name`

#### Scenario: avatar 非 URL

- **WHEN** 提交 `avatar` 字段非空且不是 `http://` 或 `https://` 开头
- **THEN** 返回 400，错误码 `invalid_avatar_url`

#### Scenario: avatar 缺省允许

- **WHEN** 提交 `avatar` 字段为空字符串或未提供
- **THEN** DB 存空字符串，不报错

### Requirement: TeamResponse 字段约定

系统 SHALL 在 Team 详情 / 列表响应中包含统计字段，前端无需额外请求即可展示卡片信息。

#### Scenario: 响应字段

- **WHEN** 任何返回 TeamResponse 的端点
- **THEN** body 字段包含：
  - `team_id` (string)
  - `name` (string)
  - `description` (string，无则空)
  - `avatar` (string，无则空)
  - `member_count` (int, JOIN COUNT)
  - `agent_count` (int, 仅未软删 Agent)
  - `role` (string, 当前用户在该 Team 的角色；平台 Admin 跨 Team 视图时为 "admin"（虚拟）)
  - `created_at` (RFC3339)
  - `updated_at` (RFC3339)
- **AND** SHALL NOT 包含 `deleted_at`（除非平台 Admin 跨 Team 视图带 `include_deleted=true`）
