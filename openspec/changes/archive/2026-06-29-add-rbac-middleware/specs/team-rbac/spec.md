# Spec Delta: team-rbac

## ADDED Requirements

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
