# Change: Team 管理与 onboarding 流程

## Why

`team-rbac` spec 已定义 Team / Team Member / Agent Member 三张表与角色矩阵，`add-rbac-middleware` 已提供 `RequireTeamRole` / `RequirePlatformAdmin`。但还没有真正能让用户创建 Team、邀请成员、列出 Team 下 Agent 的业务 API；首登用户也没有 onboarding 引导。本 proposal 把 Team 子域 CRUD 与成员管理一次性补齐，作为后续 Agent 业务的入口。

落地目标：用户登录后即可创建 Team、加入 Team、看到 Team 卡片，进入 Team 后能看到（暂时为空的）Agent 列表，为 Phase 5 Agent CRUD 做铺垫。

## What Changes

- 新增 Team CRUD handler：`POST/GET/PATCH/DELETE /api/teams`、`GET /api/teams/{tid}`
- 新增 Team 成员 handler：`GET/POST/PATCH/DELETE /api/teams/{tid}/members[/{uid}]`
- 新增 Agent 列表壳 handler：`GET /api/teams/{tid}/agents`（先返回空数组 + 分页结构，等 Phase 5 接管）
- 新增 onboarding 端点：`GET /api/onboarding`（返回当前用户的 Team 数量 + 引导建议）
- 新增平台 Admin 端点：`GET /api/admin/teams`、`POST /api/admin/teams/{tid}/owner`
- 创建 Team 时自动写入 `team_members` Owner 行（事务）
- 删除 Team 时若 Team 下仍有未软删 Agent，返回 409
- 改成员角色 / 删除成员 触发 `rbac.Invalidate(team_id, user_id)` 立即让缓存失效

## Impact

- 影响 spec：`team-rbac` ADDED Requirements（增 Team / 成员业务行为细节，不与已有 Requirement 冲突，全部为新增）
- 影响代码：
  - 新建 `internal/gateway/handler/team_handler.go`
  - 新建 `internal/gateway/handler/team_member_handler.go`
  - 新建 `internal/gateway/handler/onboarding_handler.go`
  - 新建 `internal/gateway/handler/admin_team_handler.go`
  - 新建 `internal/store/pg/queries/teams.sql`（CRUD + 列表）
  - 扩展 `internal/store/pg/queries/team_members.sql`（增 list / add / patch / delete）
  - 修改 `internal/gateway/server.go` 注册路由
  - 新建 `internal/model/team.go`（请求 / 响应 DTO）

## Dependencies

- `add-schema-identity-org`（提供 `teams` / `team_members` 表）
- `add-schema-agents`（提供 `agents` / `agent_members` 表，用于删除前校验）
- `add-oidc-github-login`（提供 user_id context）
- `add-rbac-middleware`（提供 `RequireTeamRole` / `RequirePlatformAdmin`）

## Non-goals

- 不实现 Team 邀请链接 / 邮箱邀请流（v0.2，先用直接 add user_id）
- 不实现 Agent CRUD（Phase 5 `add-agent-crud-lifecycle`）
- 不实现跨 Team 迁移 Agent（Phase 10 cronjob 接管）
- 不实现 Team 软删除恢复（删除直接软删后，30 天清理由运维 proposal 处理）
- 不实现 Team Avatar 上传（先支持外链 URL，文件上传留给前端 proposal）
