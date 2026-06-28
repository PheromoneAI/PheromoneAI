# Tasks

## 1. sqlc 查询

- [ ] 1.1 `internal/store/pg/queries/teams.sql`：
  - `CreateTeam(team_id, name, description, avatar, created_by, created_at, updated_at)`
  - `GetTeamByID(team_id) → team`（仅未软删）
  - `ListTeamsByUser(user_id) → []team`（JOIN team_members）
  - `ListAllTeamsForAdmin(limit, offset)`（不过滤成员）
  - `UpdateTeam(team_id, name, description, avatar, updated_at)`
  - `SoftDeleteTeam(team_id, deleted_at)`
  - `CountAgentsByTeam(team_id) → int`（用于删除前校验）
- [ ] 1.2 `internal/store/pg/queries/team_members.sql` 补充：
  - `ListTeamMembers(team_id) → []member`（JOIN users 拿 login/avatar）
  - `AddTeamMember(team_id, user_id, role, joined_at)`
  - `UpdateTeamMemberRole(team_id, user_id, role)`
  - `RemoveTeamMember(team_id, user_id)`
  - `CountTeamOwners(team_id) → int`（防止删除最后 Owner）

## 2. DTO 与请求校验

- [ ] 2.1 `internal/model/team.go` 定义：
  - `CreateTeamRequest { name, description?, avatar? }`
  - `UpdateTeamRequest { name?, description?, avatar? }`
  - `TeamResponse { team_id, name, description, avatar, member_count, agent_count, role, created_at, updated_at }`
  - `AddMemberRequest { user_id, role }`，role ∈ {owner, admin, member}
  - `UpdateMemberRoleRequest { role }`
- [ ] 2.2 校验：
  - `name` 长度 1-128，禁止控制字符（用 unicode.IsControl）
  - `role` 严格枚举
  - `avatar` 是 URL（无则跳过）

## 3. Team CRUD handler

- [ ] 3.1 `POST /api/teams`：
  - 任意已登录用户可调用
  - 生成 `team_id = "team-" + nanoid(8)`
  - 事务内：插入 teams + 插入 team_members(owner)
  - 返回 201 + TeamResponse（role=owner）
- [ ] 3.2 `GET /api/teams`：
  - 列出当前用户所属的 Team（含 role 字段）
  - 平台 Admin 仍按其 team_members 关系列出（要跨 Team 用 admin 端点）
- [ ] 3.3 `GET /api/teams/{tid}`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - 返回 TeamResponse + 当前用户角色
- [ ] 3.4 `PATCH /api/teams/{tid}`：
  - 中间件：`RequireTeamRole("owner")`
  - 允许改 name / description / avatar
- [ ] 3.5 `DELETE /api/teams/{tid}`：
  - 中间件：`RequireTeamRole("owner")`
  - 检查 `CountAgentsByTeam` > 0 时返回 409 `team_has_agents`
  - 软删除（`deleted_at = NOW()`）
  - `rbac.InvalidateTeam(team_id)`

## 4. Team 成员 handler

- [ ] 4.1 `GET /api/teams/{tid}/members`：
  - `RequireTeamRole("owner","admin","member")`
  - 返回 `[{user_id, login, avatar, role, joined_at}]`
- [ ] 4.2 `POST /api/teams/{tid}/members`：
  - `RequireTeamRole("owner","admin")`（admin 不能加 owner 角色——业务层校验）
  - 校验目标 `user_id` 在 users 表存在
  - 已是成员 → 409 `member_exists`
  - 写 team_members + `rbac.Invalidate(team_id, user_id)`
- [ ] 4.3 `PATCH /api/teams/{tid}/members/{uid}`：
  - `RequireTeamRole("owner")`
  - 如目标当前是 owner 且新 role != owner → 校验 `CountTeamOwners > 1`，否则 409 `last_owner`
  - 更新 + invalidate cache
- [ ] 4.4 `DELETE /api/teams/{tid}/members/{uid}`：
  - `RequireTeamRole("owner","admin")`
  - admin 不能删 owner（业务层 403 `cannot_remove_owner`）
  - 自己删自己 owner 时同样要 CountTeamOwners > 1
  - delete + invalidate

## 5. Agent 列表壳

- [ ] 5.1 `GET /api/teams/{tid}/agents`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - 暂时返回 `{items: [], page: 1, page_size: 20, total: 0}`
  - Phase 5 接管真实查询，但 URL / 中间件 / 错误码不变（前端可立即上线）

## 6. Onboarding 端点

- [ ] 6.1 `GET /api/onboarding`：
  - 任意已登录用户
  - 返回 `{has_team: bool, team_count: int, suggestion: "create_team" | "wait_invite" | "ready"}`
  - has_team=false → suggestion=create_team
  - has_team=true → suggestion=ready
- [ ] 6.2 前端契约：用此端点判断登录后跳 `/onboarding` 还是 `/teams`

## 7. 平台 Admin 端点

- [ ] 7.1 `GET /api/admin/teams`：
  - 中间件：`RequirePlatformAdmin`
  - 支持 `?q=keyword&page=1&page_size=20`
  - 返回所有 Team（含软删？默认仅未软删，`?include_deleted=true` 含软删）
- [ ] 7.2 `POST /api/admin/teams/{tid}/owner`：
  - 中间件：`RequirePlatformAdmin`
  - body `{user_id}` — 指派新 Owner
  - 事务内：将目标用户写 team_members owner，invalidate cache
  - 用于处理"唯一 Owner 离职"场景

## 8. 错误码

- [ ] 8.1 错误码：
  - `invalid_team_name` (400)
  - `team_not_found` (404)
  - `team_has_agents` (409)
  - `member_exists` (409)
  - `last_owner` (409)
  - `cannot_remove_owner` (403)
  - `target_user_not_found` (404)
- [ ] 8.2 统一通过 `httperr.Respond` 输出

## 9. 测试

- [ ] 9.1 `team_handler_test.go`：
  - 创建 Team → 创建者自动成为 owner
  - List Teams 返回当前用户所属
  - 非成员访问 GET /api/teams/{tid} 403
  - owner PATCH 成功，admin PATCH 403
  - 有 Agent 时 DELETE 409
- [ ] 9.2 `team_member_handler_test.go`：
  - 加成员后 RBAC 中间件立即生效（验证 invalidate）
  - 删除最后一个 owner 409
  - admin 删 owner 403
- [ ] 9.3 `onboarding_handler_test.go`：
  - 新用户 has_team=false
  - 加入 Team 后 has_team=true

## 10. 集成测试

- [ ] 10.1 testcontainers PG：完整跑 create team → add member → patch role → list members → delete member 流程
- [ ] 10.2 验证软删除后该 Team 不再出现在 `GET /api/teams`

## 11. 文档

- [ ] 11.1 README 新增「Team API」章节示例
- [ ] 11.2 docs/api.md 列出端点表
