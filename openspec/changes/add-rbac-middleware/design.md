# Design Decisions

## Team Owner 短路

`team-rbac` spec 明确：Team Owner 无视 Agent 级 RBAC。中间件实现：
```
RequireAgentRole(roles...):
  1. is_platform_admin? → pass
  2. agent_id → team_id
  3. team_members(team_id, user_id).role == 'owner'? → pass
  4. agent_members(agent_id, user_id).role in roles? → pass
  5. otherwise 403
```

每次 Agent 操作可能查 3 次 DB（agent.team_id → team_members → agent_members），用 30s LRU 缓存减少压力。

## LRU 库选型

`hashicorp/golang-lru/v2`：
- Go 标准 LRU 实现，社区主流
- 支持泛型（Go 1.18+）
- 不引入 TTL，自己包装即可

不选 `patrickmn/go-cache`：通用但不支持 LRU 容量限制。

## 缓存失效策略

| 事件 | 失效项 |
|------|--------|
| 改 team_members | (team_id, user_id) |
| 改 agent_members | (agent_id, user_id) |
| 改 agents.team_id（理论上不允许） | (agent_id) → team_id |
| 改 users.is_platform_admin | 全表（重启或全 invalidate） |

业务模块负责调 `Invalidate` 失效缓存。短 TTL（30s）作为兜底，避免业务忘了 invalidate 导致权限滞后。

## Agent name vs agent_id

URL 通常用 name（用户友好）：
- `/api/agents/rewriter/...`

但 name 仅 Team 内唯一，跨 Team 可能重复。解决方式：
- API 路径强制带 team_id 或 team_name：`/api/teams/{tid}/agents/{name}/...`
- 或 URL 用 agent_id（如 `/api/agents/agent_xxx/...`），可读性差但全局唯一

**采纳折中方案**：
- 内部管理 API（`/api/agents/{name}/...`）：name 解析时按 RBAC user 关联的 Team 限定（多 Team 命中 → 选最近活跃 / 报错）
- 外部 API（`/api/v1/agents/{id}/...`）：用 agent_id（外部调用方不需要 team 上下文）

## RequirePlatformAdmin

平台级管理端点（如跨 Team 列表、Skill / MCP 注册表管理）需要此中间件。仅查 context 中的 `is_platform_admin` 字段，不查 DB（已在 AuthMiddleware 中预查并缓存）。

## 缓存 vs 性能

LRU 容量 1024（覆盖 1024 个 (team/agent, user) 组合的热点）：
- 中等团队规模（< 100 用户、< 50 Agent）足够全量缓存
- 小内存占用（每条几十字节）

## 错误信息脱敏

403 错误体不暴露具体角色：
- ❌ `"current role: member, required: admin"`
- ✅ `"agent_role_denied"`

避免攻击者通过错误信息推断权限结构。

## 操作审计

本 proposal 不实现操作审计（如"用户 X 尝试访问 Agent Y 失败"）。审计日志由 monitoring/cronjobs proposal 在统一日志层处理。

## ParseUint vs 字符串

agent_id / team_id 字符串格式（如 `agent_xyz`、`team_abc`），不是数字。中间件不解析格式，直接传 string 给 store。

## 进程装配归属

按 `openspec/ARCHITECTURE.md`：

| 模块 | 装配在 | 用途 |
|------|--------|------|
| `RequireTeamRole(roles...)` | **admin only** | Team 级 RBAC，挂在 admin `/api/teams/*`、`/api/agents/*`（创建路径） |
| `RequireAgentRole(roles...)` | **admin only** | Agent 级 RBAC，挂在 admin `/api/agents/{name}/*` |
| `RequirePlatformAdmin()` | **admin only** | 仅 admin `/api/admin/*` 用 |
| RBAC LRU cache | admin 进程内 | 30s TTL，写操作完成后调 Invalidate |
| Redis Pub/Sub 失效广播 | v0.2 | v0.1 单 admin 副本无需跨进程失效 |

gateway 进程**不引入** RBAC 中间件（外部端点用 Bearer/HMAC，A2A 用 Service Token + 可见性校验，分享端点用 share token，均与 RBAC 解耦）。

RBAC 调用方仅限 admin 业务 handler。把它放在 `internal/admin/middleware/rbac.go` 或共享包 `internal/gateway/middleware/rbac.go`（命名兼容历史 spec），在装配处 admin main 引入。
