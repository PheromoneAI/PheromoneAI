# Change: RBAC 中间件（Team/Agent 双层）

## Why

JWT 已能识别 user_id，但还无法判断"该 user 能不能改这个 Agent / 删这个 Team"。本 proposal 实现两个 RBAC 中间件，按 `team-rbac` spec 的双层矩阵执行权限校验，所有业务 handler 通过它们保护。

## What Changes

- 新增 RBAC 中间件 `RequireTeamRole` 和 `RequireAgentRole`
- Team Owner 短路逻辑（无视 Agent 级 RBAC）
- 错误响应统一为 403 `team_role_denied` / `agent_role_denied`
- 提供 sqlc 查询 + 内存 LRU 缓存（短 TTL 加速 hot path）
- 暴露 helper：`func RequirePlatformAdmin() gin.HandlerFunc`

## Impact

- 影响 spec：`team-rbac` ADDED Requirements（首次实现）
- 影响代码：
  - 新建 `internal/gateway/middleware/rbac.go`
  - 新建 `internal/store/pg/queries/team_members.sql`、`agent_members.sql`
  - 修改 `internal/gateway/server.go` 提供 RBAC 配置

## Dependencies

- `add-schema-identity-org`
- `add-schema-agents`
- `add-oidc-github-login`（提供 user_id context）

## Non-goals

- 不实现 Team / Agent CRUD API（由对应业务 proposal）
- 不实现"操作审计日志"（运维 proposal 处理）
