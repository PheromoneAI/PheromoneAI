# Tasks

## 1. sqlc 查询

- [x] 1.1 `internal/store/pg/queries/team_members.sql`：
  - `GetTeamMemberRole(team_id, user_id) → role` 
  - `IsTeamOwner(team_id, user_id) → bool`
- [x] 1.2 `internal/store/pg/queries/agent_members.sql`：
  - `GetAgentMemberRole(agent_id, user_id) → role`
- [x] 1.3 `agents.sql`：
  - `GetAgentTeamID(agent_id) → team_id`

## 2. 中间件实现

- [x] 2.1 `internal/gateway/middleware/rbac.go`：
```go
type Store interface {
    GetTeamMemberRole(ctx, teamID, userID) (string, error)
    IsTeamOwner(ctx, teamID, userID) (bool, error)
    GetAgentMemberRole(ctx, agentID, userID) (string, error)
    GetAgentTeamID(ctx, agentID) (string, error)
}

type RBAC struct { store Store; cache *lru.Cache }

func (r *RBAC) RequireTeamRole(roles ...string) gin.HandlerFunc
func (r *RBAC) RequireAgentRole(roles ...string) gin.HandlerFunc
func (r *RBAC) RequirePlatformAdmin() gin.HandlerFunc
```
- [x] 2.2 `RequireTeamRole` 逻辑：
  - 从 path 参数取 `team_id`（gin: `c.Param("team_id")` 或 `c.Param("tid")`）
  - is_platform_admin → 直接放行
  - 查 team_members(team_id, user_id) role
  - role 在允许列表 → 放行
  - 否则 403 `team_role_denied`
- [x] 2.3 `RequireAgentRole` 逻辑：
  - 从 path 参数取 `agent_name` 或 `agent_id`（需先解析）
  - is_platform_admin → 放行
  - 通过 agent_id 查 team_id
  - 查 team_members 看是否 Team Owner → 是 → 放行
  - 查 agent_members(agent_id, user_id) role
  - role 在允许列表 → 放行
  - 否则 403 `agent_role_denied`
- [x] 2.4 `RequirePlatformAdmin` 逻辑：仅 is_platform_admin → 放行，否则 403

## 3. 缓存层

- [x] 3.1 用 `hashicorp/golang-lru/v2`（已是 Go 1.18+ 主流 LRU）
- [x] 3.2 缓存 key：`(team_id, user_id)` / `(agent_id, user_id)` / `(agent_id) → team_id`
- [x] 3.3 TTL 30 秒（用 `lru.NewLRU` 不带 TTL，自实现轻量过期检查）
- [x] 3.4 提供 `Invalidate(key)` 接口，业务模块（如成员变更后）调用使缓存失效

## 4. 名称→ID 解析

- [x] 4.1 Agent 路由通常用 name 而非 ID（如 `/api/agents/{name}`），需要先解析
- [x] 4.2 `func ResolveAgentByName(ctx, store, name, teamID?) (agentID, teamID, error)`
- [x] 4.3 团队歧义场景：name 在多 team 内可能重复，URL 含 team 路径段时按 team 限定
- [x] 4.4 中间件 `RequireAgentRole(roles...)` 内部调用解析后再查权限

## 5. 错误响应

- [x] 5.1 错误码列表：
  - `team_role_denied`：403
  - `agent_role_denied`：403
  - `agent_not_found`：404
  - `team_not_found`：404
- [x] 5.2 通过 `httperr.Respond` 统一返回

## 6. 测试

- [x] 6.1 `rbac_test.go`：
  - Team Owner 短路（无视 Agent 级 RBAC）
  - 普通成员按矩阵生效
  - Platform Admin 全放行
  - 缓存命中验证
  - 缓存失效后重新查 DB

## 7. 集成测试

- [x] 7.1 跑 testcontainers PG，模拟完整 RBAC 矩阵
- [x] 7.2 验证缓存与 invalidate

## 8. 文档

- [x] 8.1 docs/operations.md：缓存 TTL 配置（如需调整）
- [x] 8.2 README 加权限矩阵说明
