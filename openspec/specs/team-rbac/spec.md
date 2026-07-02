# team-rbac Specification

## Purpose

定义 pheromoneai 的组织模型（Team → Agent 两层）、角色权限矩阵（Team 三角色 + Agent 三角色叠加）和可见性规则。Agent 是 Team 资产，不是个人工具。

详细背景见 `docs/requirements/02-product-model.md`。
## Requirements
### Requirement: Team 数据模型

系统 SHALL 提供 `teams` 表作为 Agent 的组织容器，所有 Agent 必须归属某个 Team。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| team_id | VARCHAR(64) | 是 | 主键，如 `team_xxx` |
| name | VARCHAR(128) | 是 | Team 名称 |
| description | TEXT | 否 | 描述，默认空字符串 |
| avatar | VARCHAR(512) | 否 | 头像 URL |
| created_by | VARCHAR(64) | 是 | 创建者 user_id |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |
| deleted_at | TIMESTAMPTZ | 否 | 软删除时间戳 |

#### Scenario: 创建 Team

- **WHEN** 已登录用户 POST `/api/teams` 提交 `{name, description?, avatar?}`
- **THEN** 系统插入 `teams` 行，`created_by = 当前 user_id`
- **AND** 自动在 `team_members` 插入一行 `(team_id, user_id, role="owner")`
- **AND** 返回 201，body 包含新 `team_id`

#### Scenario: 任意用户都可创建 Team

- **WHEN** 任意已登录用户调用 `POST /api/teams`
- **THEN** 不需要平台 Admin 角色
- **AND** 创建者自动成为该 Team Owner

#### Scenario: Team 名称限制

- **WHEN** 创建 Team 时 `name` 为空、超过 128 字、或包含控制字符
- **THEN** 返回 400 Bad Request，错误码 `invalid_team_name`

---

### Requirement: Team 成员表与角色

系统 SHALL 使用 `team_members` 表管理用户与 Team 的归属关系，每条记录代表一个用户在一个 Team 中的角色。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| team_id | VARCHAR(64) | 是 | 外键，REFERENCES teams(team_id) ON DELETE CASCADE |
| user_id | VARCHAR(64) | 是 | 外键，REFERENCES users(user_id) |
| role | VARCHAR(16) | 是 | `owner` / `admin` / `member`，默认 `member` |
| joined_at | TIMESTAMPTZ | 是 | 加入时间 |

主键：`(team_id, user_id)`。索引：`ix_team_members_user(user_id)`。

**角色权限矩阵：**

| 操作 | Owner | Admin | Member |
|------|:-----:|:-----:|:------:|
| 删除 Team / 改 Team 设置 | ✅ | ❌ | ❌ |
| 管理所有 Team 成员 | ✅ | ✅ | ❌ |
| 创建 Agent | ✅ | ✅ | ✅ |
| 增删改 Team 下所有 Agent | ✅ | ✅ | ❌ |
| 查看 Team 下所有 Agent | ✅ | ✅ | ✅ |
| 管理 Team 模型池 | ✅ | ❌ | ❌ |

#### Scenario: Team Owner 对所有 Agent 拥有 Admin 权限

- **WHEN** 用户 U 是 Team T 的 Owner
- **AND** Agent A 属于 Team T
- **AND** U 未在 `agent_members(A, U)` 中
- **THEN** U 对 A 的权限视为 Agent Admin，无视 Agent 级 RBAC
- **AND** RBAC 中间件查 `team_members(T, U, role='owner')` 命中后直接放行

#### Scenario: Member 创建 Agent

- **WHEN** Team Member 在 Team 下 POST `/api/teams/{tid}/agents` 创建 Agent
- **THEN** 允许创建
- **AND** 创建后 `agents.created_by = 当前 user_id`（仅审计）
- **AND** 自动在 `agent_members` 插入 `(agent_id, user_id, role="admin")`

---

### Requirement: Agent 级 RBAC 表

系统 SHALL 使用 `agent_members` 表在 Team 角色基础上叠加 Agent 级权限，最终权限 = Team 角色 ∩ Agent 角色（Team Owner 例外，见上）。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| agent_id | VARCHAR(64) | 是 | 外键，REFERENCES agents(agent_id) ON DELETE CASCADE |
| user_id | VARCHAR(64) | 是 | 外键，REFERENCES users(user_id) |
| role | VARCHAR(16) | 是 | `admin` / `write` / `read`，默认 `read` |
| added_by | VARCHAR(64) | 否 | 添加者 user_id |
| added_at | TIMESTAMPTZ | 是 | 加入时间 |

主键：`(agent_id, user_id)`。索引：`ix_agent_members_user(user_id)`。

**Agent 角色权限矩阵：**

| 操作 | Admin | Write | Read |
|------|:-----:|:-----:|:----:|
| 查看 Agent 详情 / 日志 | ✅ | ✅ | ✅ |
| 沙盒测试（内嵌聊天） | ✅ | ✅ | ❌ |
| 修改 Agent 配置 | ✅ | ✅ | ❌ |
| 修改可见性（Private/Public） | ✅ | ❌ | ❌ |
| 管理 API 凭证（AK/SK/Token） | ✅ | ❌ | ❌ |
| 管理 `agent_members` 列表 | ✅ | ❌ | ❌ |
| 删除 Agent | ✅ | ❌ | ❌ |

#### Scenario: 权限矩阵叠加示例 1（Team Member + Agent Write）

- **WHEN** 用户 U 是 Team T 的 Member，是 Agent A 的 Write 角色
- **AND** A 属于 T
- **THEN** U 可在 A 的沙盒测试、可修改 A 配置
- **AND** U 不能改 A 的可见性、不能管理 A 的凭证、不能删 A

#### Scenario: 权限矩阵叠加示例 2（Team Member + Agent Read）

- **WHEN** 用户 U 是 Team T 的 Member，是 Agent A 的 Read 角色
- **THEN** U 仅可查看 A 详情和日志
- **AND** U 不能在沙盒测试 A、不能改配置

#### Scenario: 撤回 Agent 权限

- **WHEN** Agent Admin 调用 `DELETE /api/agents/{name}/members/{uid}`
- **THEN** 删除 `agent_members(agent_id, user_id)` 行
- **AND** 不影响该用户的 Team 角色
- **AND** 该用户对此 Agent 的权限退化为 Team 角色单独决定的权限（Team Owner 仍是 Admin，其他角色按 Team 矩阵）

---

### Requirement: Agent 可见性

系统 SHALL 在 `agents` 表通过 `visibility` 字段控制 Agent 的可见范围，影响跨 Team 发现和 A2A 调用。

| 可见性 | 含义 | A2A 影响 |
|--------|------|---------|
| `private` | 仅显式授权的人和同 Team 成员可见 | 仅同 Team 内 Agent 可调用 |
| `public` | 平台内所有 Team 可见 | 所有 Team 的 Agent 都可调用 |

#### Scenario: 新建 Agent 默认 private

- **WHEN** 创建 Agent 未指定 `visibility`
- **THEN** `agents.visibility` 写入 `private`

#### Scenario: 切换为 public

- **WHEN** Agent Admin（或 Team Owner）调用 `PATCH /api/agents/{name} {visibility: "public"}`
- **THEN** 更新 `agents.visibility = "public"`
- **AND** 此后该 Agent 出现在跨 Team 的发现接口（A2A `discover_agents`）
- **AND** 任何 Team 的 Agent 都可通过 A2A 调用它

#### Scenario: 跨 Team 调用 private Agent 被拒

- **WHEN** Team T1 的 Agent A 尝试 A2A 调用 Team T2 的 Agent B
- **AND** B 的 `visibility = "private"`
- **AND** A 与 B 不在同一 Team
- **THEN** 调用被 A2A 路由层拒绝，返回错误 `agent_not_visible`

---

### Requirement: API 端点

系统 SHALL 提供以下 RBAC 管理 API，所有端点要求 JWT 鉴权。

#### Scenario: Team 管理端点

- **GIVEN** 已登录用户
- **THEN** 系统提供：
  - `POST /api/teams` — 创建 Team（任意用户）
  - `GET /api/teams` — 列出当前用户所属的 Team
  - `GET /api/teams/{tid}` — Team 详情（Team Member 以上）
  - `PATCH /api/teams/{tid}` — 改 Team 设置（Team Owner）
  - `DELETE /api/teams/{tid}` — 删除 Team（Team Owner，软删除）

#### Scenario: Team 成员管理端点

- **GIVEN** 已登录用户
- **THEN** 系统提供：
  - `GET /api/teams/{tid}/members` — 列出 Team 成员（Team Member 以上）
  - `POST /api/teams/{tid}/members` — 添加成员（Team Owner 或 Admin），body `{user_id, role}`
  - `PATCH /api/teams/{tid}/members/{uid}` — 改成员角色（Team Owner）
  - `DELETE /api/teams/{tid}/members/{uid}` — 移除成员（Team Owner 或 Admin）

#### Scenario: Agent 成员管理端点

- **GIVEN** 已登录用户
- **THEN** 系统提供：
  - `GET /api/agents/{name}/members` — 列出 Agent 成员（Agent Read 以上）
  - `POST /api/agents/{name}/members` — 添加成员（Agent Admin），body `{user_id, role}`
  - `PATCH /api/agents/{name}/members/{uid}` — 改成员角色（Agent Admin）
  - `DELETE /api/agents/{name}/members/{uid}` — 移除成员（Agent Admin）

---

### Requirement: 平台启动流程

系统 SHALL 在用户首次登录时引导其加入或创建 Team，未加入任何 Team 的用户无法访问 Agent 列表。

#### Scenario: 首次登录无 Team 归属

- **WHEN** 用户登录后查询 `GET /api/teams` 返回空数组
- **THEN** 前端跳转 `/onboarding`
- **AND** 提供「创建 Team」和「等待 Team Admin 邀请」两个引导选项

#### Scenario: 平台 Admin 跨 Team 视图

- **WHEN** 平台 Admin（`users.is_platform_admin=true`）调用 `GET /api/admin/teams`
- **THEN** 返回所有 Team 列表（无视成员关系）
- **AND** 平台 Admin 可见所有 Team 详情、Agent 列表、模型注册表、系统配置

---

### Requirement: 离职处理

系统 SHALL 支持成员离职场景，Agent 是 Team 资产、`agents.created_by` 仅审计字段，不影响 Agent 存续。

#### Scenario: 离职者是 Agent 唯一 Admin

- **WHEN** 用户 U 从 Team T 离职，从 `team_members` 和 `agent_members` 移除
- **AND** 某 Agent A 在 `agent_members` 中无其他 Admin
- **THEN** Team Owner 或 Admin SHALL 通过 `POST /api/agents/{name}/members` 重新指派新 Admin
- **AND** 在指派完成前，A 仍可通过 Team Owner 的全局 Admin 权限管理

#### Scenario: Team 唯一 Owner 离职

- **WHEN** 一个 Team 的唯一 Owner 离职
- **THEN** 平台 Admin SHALL 通过 `POST /api/admin/teams/{tid}/owner` 指派新 Owner
- **AND** 该操作要求 `is_platform_admin=true`

#### Scenario: 整个 Team 解散

- **WHEN** 平台 Admin 决定解散 Team T
- **THEN** 平台 Admin SHALL 先调用 `POST /api/admin/agents/migrate` 将 T 下所有 Agent 迁移到目标 Team
- **AND** 再调用 `DELETE /api/teams/{tid}` 软删除 Team

### Requirement: RBAC 中间件接口

系统 SHALL 提供 `RBAC` 结构体，导出 `RequireTeamRole`、`RequireAgentRole`、`RequirePlatformAdmin` 三个中间件工厂方法。

#### Scenario: 接口定义

- **GIVEN** `internal/gateway/middleware/rbac.go`
- **THEN** 导出方法签名：
```go
func (r *RBAC) RequireTeamRole(roles ...string) gin.HandlerFunc
func (r *RBAC) RequireAgentRole(roles ...string) gin.HandlerFunc
func (r *RBAC) RequirePlatformAdmin() gin.HandlerFunc
```

#### Scenario: 依赖注入

- **GIVEN** `RBAC` 构造函数
- **THEN** 接受 `Store` 接口 + LRU 缓存配置
- **AND** Store 接口含 `GetTeamMemberRole / IsTeamOwner / GetAgentMemberRole / GetAgentTeamID`

### Requirement: Team 角色校验

系统 SHALL 在 `RequireTeamRole(roles...)` 中先放行平台 Admin，再查 team_members，按允许列表判断。

#### Scenario: 平台 Admin 短路

- **WHEN** 请求 context 中 `is_platform_admin == true`
- **THEN** 中间件直接 `c.Next()`
- **AND** 不查 DB

#### Scenario: 角色匹配通过

- **WHEN** team_members(team_id, user_id).role 在允许列表中
- **THEN** 调用 `c.Next()`
- **AND** 不修改 context（角色信息可由 handler 自己查需要时取）

#### Scenario: 角色不匹配

- **WHEN** 用户在 team_members 中存在但 role 不在允许列表
- **THEN** 返回 403，错误码 `team_role_denied`，body 不暴露用户实际角色
- **AND** `c.Abort()`

#### Scenario: 非 Team 成员

- **WHEN** team_members 中无 (team_id, user_id) 行
- **THEN** 返回 403 `team_role_denied`

#### Scenario: team_id 缺失

- **WHEN** URL path 中无法解析出 team_id
- **THEN** 返回 400 `missing_team_id`

### Requirement: Agent 角色校验

系统 SHALL 在 `RequireAgentRole(roles...)` 中按顺序检查：平台 Admin → Team Owner → Agent 级 role。

#### Scenario: 完整决策树

- **WHEN** 请求需要 Agent 级权限
- **THEN** 中间件依序：
  1. `is_platform_admin == true` → 放行
  2. 用 agent_id 查 agents.team_id
  3. agent 不存在 → 404 `agent_not_found`
  4. is_team_owner(team_id, user_id) → 放行（无视 Agent 级 RBAC）
  5. agent_members(agent_id, user_id).role 在允许列表 → 放行
  6. otherwise 403 `agent_role_denied`

#### Scenario: name → id 解析失败

- **WHEN** URL 用 name 但 Team 内无对应 Agent
- **THEN** 返回 404 `agent_not_found`

### Requirement: 平台 Admin 校验

系统 SHALL 提供 `RequirePlatformAdmin` 中间件，仅 is_platform_admin=true 用户可通过。

#### Scenario: Admin 通过

- **WHEN** context 中 `is_platform_admin == true`
- **THEN** 中间件放行

#### Scenario: 非 Admin 拒绝

- **WHEN** `is_platform_admin == false` 或不存在
- **THEN** 返回 403 `platform_admin_required`

### Requirement: 缓存层

系统 SHALL 在中间件内使用 LRU 缓存减少 RBAC 查询的 DB 压力，TTL 30 秒。

#### Scenario: 缓存命中

- **WHEN** 30 秒内对同一 (team_id, user_id) 重复查询
- **THEN** 第二次起从缓存返回
- **AND** 不查 DB

#### Scenario: TTL 过期

- **WHEN** 缓存项写入超过 30 秒
- **THEN** 重新查 DB 并刷新缓存

#### Scenario: 主动失效

- **GIVEN** 业务模块（如成员变更 handler）持有 RBAC 实例
- **THEN** 调用 `r.Invalidate(team_id, user_id)` 或 `r.InvalidateAgent(agent_id)` 立即清除缓存

### Requirement: 错误响应不泄露权限信息

系统 SHALL 在 403 错误响应中仅返回错误码，不暴露用户当前角色或具体缺失权限。

#### Scenario: 错误响应内容

- **WHEN** 任何 RBAC 中间件触发 403
- **THEN** body 形如：
```json
{"error":"team_role_denied", "message":"Permission denied", "trace_id":"..."}
```
- **AND** SHALL NOT 含具体角色名 / 期望角色列表

### Requirement: Agent name 解析

系统 SHALL 在 RBAC 中间件内将 Agent name 解析为 agent_id，name 仅 Team 内唯一。

#### Scenario: 单一 Team 上下文

- **WHEN** URL 含 `/api/teams/{tid}/agents/{name}/...`
- **THEN** 中间件按 `(team_id, name)` 唯一定位 agent_id
- **AND** 命中后查 RBAC

#### Scenario: 无 Team 上下文

- **WHEN** URL 仅 `/api/agents/{name}/...`，无 team_id
- **THEN** 按 user 所属 Team 集合查
- **AND** 命中一条则使用
- **AND** 命中多条 → 400 `agent_name_ambiguous`
- **AND** 命中 0 条 → 404

### Requirement: 集成测试

系统 SHALL 通过集成测试覆盖完整 RBAC 矩阵，至少包含：

- Team Owner 对所有 Agent 拥有 Admin 权限
- Member + Agent Write 可改配置但不能改 visibility
- Member + Agent Read 仅能查看
- Member 无 Agent 角色不能访问
- Platform Admin 全放行
- 缓存失效后立即生效

#### Scenario: 矩阵覆盖

- **WHEN** 集成测试运行
- **THEN** 至少包含上述 6 个场景
- **AND** 每个场景独立 DB 状态（不依赖前一场景）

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

### Requirement: Agent 列表壳端点

系统 SHALL 在 Team 详情下提供 Agent 列表端点路由占位；当 `add-agent-crud-lifecycle` 部署后，占位逻辑由真实查询替换，URL / 中间件 / 错误码契约保持不变。

#### Scenario: 替换为真实查询

- **WHEN** `add-agent-crud-lifecycle` 部署后 Team Member GET `/api/teams/{tid}/agents`
- **THEN** Gateway 走真实查询：JOIN agents WHERE team_id=? AND deleted_at IS NULL
- **AND** 支持 `?status=`、`?q=`、`?page=`、`?page_size=`
- **AND** 排序 updated_at DESC
- **AND** body 结构仍为 `{items, page, page_size, total}`，items 内字段升级为完整 AgentResponse

#### Scenario: 非成员访问拒绝

- **WHEN** 非 Team 成员访问 `/api/teams/{tid}/agents`
- **THEN** 返回 403 `team_role_denied`

### Requirement: Team 改名重名友好 409

系统 SHALL 在 Team 更新（PATCH `/api/teams/{tid}`）时，若新 `name` 与其他未软删 Team 冲突（违反部分唯一索引 `ix_teams_name WHERE deleted_at IS NULL`，DB 错误码 23505），返回友好 409 而非原始 DB 错误。与创建 Team（`createTeam`）的 `isUniqueViolation → ErrTeamNameTaken` 转换保持一致。

#### Scenario: 改名重名返回 409

- **WHEN** Team Owner PATCH `/api/teams/{tid}` 提交的 `name` 已被其他未软删 Team 占用
- **THEN** 返回 409，错误码 `team_name_taken`
- **AND** 响应不泄露原始 DB 错误

#### Scenario: 改名为自身当前名允许

- **WHEN** Team Owner PATCH `/api/teams/{tid}` 提交的 `name` 等于该 Team 当前名
- **THEN** 不触发唯一冲突，正常更新（或无变化）返回 200

### Requirement: 名称与字段校验

系统 SHALL 在 Team 创建 / 更新前校验 `name` 与 `avatar` 字段格式。`avatar` 允许 http(s) URL 或 `/api/uploads/` 开头的相对路径（由头像上传端点 `add-avatar-uploads` 引入），兼容外部图床与本地上传。

#### Scenario: name 非法

- **WHEN** 提交 `name` 为空、超过 128 字符、或包含 `unicode.IsControl` 字符
- **THEN** 返回 400，错误码 `invalid_team_name`

#### Scenario: avatar 非 URL

- **WHEN** 提交 `avatar` 字段非空且既不是 `http://`/`https://` 开头，也不是 `/api/uploads/` 开头
- **THEN** 返回 400，错误码 `invalid_avatar_url`

#### Scenario: avatar 缺省允许

- **WHEN** 提交 `avatar` 字段为空字符串或未提供
- **THEN** DB 存空字符串，不报错

#### Scenario: avatar 接受上传相对路径

- **WHEN** 提交 `avatar` 为 `/api/uploads/abc.png`（由 POST /api/uploads 返回）
- **THEN** 校验通过，DB 存该相对路径
- **AND** TeamResponse 的 `avatar` 字段返回该相对路径，前端直接作为图片 src 使用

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

### Requirement: Team 用量端点

系统 SHALL 提供 `GET /api/teams/{tid}/usage`（JWT 鉴权，Team Member 以上可看）端点，返回该 Team 下所有未软删 Agent 的用量聚合数据，供工作空间用量页展示。

#### Scenario: 成功返回用量聚合

- **WHEN** 已登录 Team Member（含 admin/owner）GET `/api/teams/{tid}/usage`
- **THEN** 返回 200，body 含：
  - `total_calls`：窗口内 team 下所有 agent 的 runs 总数
  - `total_tokens`：窗口内 total_tokens 求和
  - `window_days`：聚合时间窗（默认 30）
  - `agents`：数组，每项含 `agent_id`、`name`、`calls`、`total_tokens`、`rpm_current`、`quota_limit`（按 calls 降序）
  - `trend`：数组，每项含 `date`、`calls`、`total_tokens`（按天，最近 30 天）

#### Scenario: 空 Team 返回空结构

- **WHEN** Team 下无未软删 Agent
- **THEN** 返回 200，`total_calls: 0, total_tokens: 0, agents: [], trend: []`（非 404）

#### Scenario: 权限不足

- **WHEN** 非 Team 成员 GET `/api/teams/{tid}/usage`
- **THEN** RBAC 返回 403 `team_role_denied`

#### Scenario: 聚合来源

- **GIVEN** 用量聚合数据源
- **THEN** calls/tokens/trend 来自 `runs` 表按 team 下 agent_id 聚合
- **AND** rpm_current 来自 Redis 实时计数器（按 agent key MGET 批量读取）
- **AND** quota_limit 来自 `agent_quotas` 表（按 agent_id 批量查）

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

