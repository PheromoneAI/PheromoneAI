# Tasks

## 1. DTO 与状态机

- [x] 1.1 `internal/agent/model.go`：
  - `CreateAgentRequest { name, description?, soul?, avatar?, visibility?, model_name?, tool_groups?, thinking_enabled?, reasoning_effort?, subagent_enabled?, max_concurrent_subagents?, extra_config? }`
  - `UpdateAgentRequest { ... 同上字段全部可选 }`
  - `AgentResponse { agent_id, name, description, soul, avatar, model_name, model_name_display, tool_groups, thinking_enabled, reasoning_effort, status, team_id, team_name, visibility, subagent_enabled, max_concurrent_subagents, extra_config, created_by, created_at, updated_at }`
  - `ListAgentsRequest { status?, q?, page=1, page_size=20, sort? }`
- [x] 1.2 `internal/agent/lifecycle.go`：
  - 合法转移图：
    - draft → published（publish）
    - published → disabled（disable）
    - disabled → published（publish）
    - published / disabled / draft → archived（archive）
    - archived → draft（restore）
  - 函数 `CanTransition(from, action) (to, error)` — 错误带具体原因

## 2. sqlc 查询

- [x] 2.1 `internal/store/pg/queries/agents.sql`：
  - `CreateAgent(...)` — 含 17 个字段，事务内调用
  - `GetAgentByID(agent_id) → row`（不过滤 deleted_at，调用方决定）
  - `GetAgentByTeamAndName(team_id, name) → row WHERE deleted_at IS NULL`
  - `GetAgentTeamID(agent_id) → team_id`（已被 RBAC 用，复用）
  - `ListAgentsByTeam(team_id, status_filter, q, limit, offset) → []row`
  - `CountAgentsByTeam(team_id, status_filter, q) → int`
  - `ListPublicAgents(team_id_filter?, limit, offset) → []row`（status=published AND visibility=public）
  - `UpdateAgent(agent_id, [可选字段...], updated_at)`
  - `UpdateAgentStatus(agent_id, status, updated_at)`
  - `SoftDeleteAgent(agent_id, deleted_at)`
  - `RestoreAgent(agent_id, status)` — 软删恢复，置 deleted_at=NULL
- [x] 2.2 `internal/store/pg/queries/agent_members.sql` 补充：
  - `AddAgentMember(agent_id, user_id, role, added_by, added_at)`

## 3. CRUD Handler

- [x] 3.1 `POST /api/teams/{tid}/agents`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - 生成 `agent_id = "agent-" + nanoid(8)`
  - 默认值：visibility=private、thinking_enabled=true、reasoning_effort=medium、subagent_enabled=true、max_concurrent_subagents=3
  - 必填校验：name（1-128，Team 内唯一）
  - 事务内：INSERT agents + INSERT agent_members(admin)
  - 返回 201 + AgentResponse
- [x] 3.2 `GET /api/teams/{tid}/agents`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - 默认排序 `updated_at DESC`
  - 支持 `?status=published&q=keyword&page=1&page_size=20`
  - 返回 `{items, page, page_size, total}`
  - 替换 `add-team-management` 的占位实现
- [x] 3.3 `GET /api/agents/public`：
  - 中间件：登录即可
  - 支持 `?team_id=xxx`（可选）
  - 仅返回 status=published AND visibility=public AND deleted_at IS NULL
- [x] 3.4 `GET /api/agents/{name}`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 通过 name 解析 agent_id（RBAC 中间件已做，handler 复用）
  - 返回完整 AgentResponse
- [x] 3.5 `PATCH /api/agents/{name}`：
  - 中间件：`RequireAgentRole("admin","write")`
  - 允许字段：name, description, soul, avatar, visibility, model_name, tool_groups, thinking_enabled, reasoning_effort, subagent_enabled, max_concurrent_subagents, extra_config
  - 不允许字段：agent_id, team_id, status, created_by, deleted_at（用专门的 publish/disable/archive 端点改 status）
  - visibility 改动需 Agent Admin（spec 矩阵）：内部校验，非 Admin 改 visibility 返回 403 `agent_role_denied_visibility`
  - 改 model_name 时校验对应 `team_models.id` 存在且 enabled，否则 400 `invalid_model`
  - 改 tool_groups 时校验数组内每项在 `tool.ListGroups()`，否则 400 `tool_group_unknown`
  - 写完调 `loader.Invalidate(agent_id)`
- [x] 3.6 `DELETE /api/agents/{name}`：
  - 中间件：`RequireAgentRole("admin")`
  - 软删除：`UPDATE agents SET deleted_at = NOW()`
  - 立即从所有列表 / 详情消失
  - 30 天后由 cronjob 物理清理

## 4. 生命周期 Handler

- [x] 4.1 `POST /api/agents/{name}/publish`：
  - 中间件：`RequireAgentRole("admin","write")`
  - 校验：
    - 当前 status ∈ {draft, disabled}（其他 → 409 `invalid_status_transition`）
    - `soul` 非空 → 否则 422 `soul_required`
    - `model_name` 若指定，则对应 `team_models` 行 enabled=TRUE → 否则 422 `model_not_available`
  - 状态置 published
  - **首次发布**（access_key 为 null）触发 AK/SK 生成 + Bearer Token 生成 — 但实际生成逻辑在 `add-agent-credentials` proposal；本 proposal 仅记录 hook 调用：`credentials.OnFirstPublish(ctx, agent_id)`
  - 返回 200 + AgentResponse；首次发布时响应 body 含 `secret_key` + `default_bearer_token`（display_once=true）
- [x] 4.2 `POST /api/agents/{name}/disable`：
  - 中间件：`RequireAgentRole("admin","write")`
  - 当前 status == published 才可；否则 409
  - 状态 → disabled
- [x] 4.3 `POST /api/agents/{name}/archive`：
  - 中间件：`RequireAgentRole("admin")`
  - 当前 status ∈ {draft, published, disabled} 都可
  - 状态 → archived
- [x] 4.4 `POST /api/agents/{name}/restore`：
  - 中间件：`RequireAgentRole("admin")`
  - 当前 status == archived 才可
  - 状态 → draft

## 5. 复制 Handler

- [x] 5.1 `POST /api/agents/{name}/duplicate`：
  - 中间件：`RequireAgentRole("admin")`
  - body `{new_name}` — 必填，Team 内唯一
  - 事务内：
    - INSERT 新 agent（copy 字段：soul, model_name, tool_groups, thinking_enabled, reasoning_effort, subagent_enabled, max_concurrent_subagents, extra_config）
    - status=draft, created_by=当前 user_id, visibility=private
    - INSERT agent_members(admin) 给当前 user
    - 复制 agent_skills 关联：`INSERT ... SELECT FROM agent_skills WHERE agent_id=$1`
    - 复制 agent_mcp_servers 关联
  - 不复制：runs, agent_memories, AK/SK, agent_api_tokens, agent_channels, agent_members（除当前用户外）
  - 返回 201 + AgentResponse（新 agent）
- [x] 5.2 跨 Team 复制：v0.1 直接 501 `cross_team_duplicate_not_supported`（接口未来同名扩展）

## 6. 导入导出 Handler

- [x] 6.1 `GET /api/agents/{name}/export`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 返回 JSON：
```json
{
  "schema_version": "v0.1",
  "name": "rewriter",
  "soul": "...",
  "model": {"provider": "anthropic", "model_name": "claude-sonnet-4-6"},
  "tool_groups": ["web"],
  "skills": [{"name": "content-style", "version": "1.0.0"}],
  "mcp_servers": [{"name": "pre_audit"}],
  "thinking_enabled": true,
  "reasoning_effort": "medium",
  "subagent_enabled": true,
  "max_concurrent_subagents": 3,
  "extra_config": {...},
  "exported_at": "2026-06-28T...Z"
}
```
  - 不导出：凭证、记忆、历史 runs、关联表的 ID（用 name + version）
  - Content-Disposition `attachment; filename="agent-{name}-export.json"`
- [x] 6.2 `POST /api/teams/{tid}/agents/import`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - body：multipart 上传 JSON 或 application/json
  - 校验：
    - `schema_version` == `v0.1`
    - `name` Team 内唯一
    - skills 中每个 name 存在且 enabled → 否则 422 `skill_not_found`
    - mcp_servers 中每个 name 存在且 enabled → 否则 422 `mcp_not_found`
    - model.provider + model_name 在 `team_models` 有匹配（按 provider + model_name 双字段查）→ 否则 422 `model_not_matched`
  - 通过：事务内 INSERT agents + agent_members(admin) + 关联表
  - 返回 201

## 7. 错误码

- [x] 7.1 错误码：
  - `invalid_agent_name` (400)
  - `agent_name_taken` (409)
  - `invalid_status_transition` (409)
  - `soul_required` (422)
  - `model_not_available` (422)
  - `model_not_matched` (422)
  - `tool_group_unknown` (400)
  - `cross_team_duplicate_not_supported` (501)
  - `invalid_export_schema` (400)
  - `agent_role_denied_visibility` (403)
- [x] 7.2 通过 `httperr.Respond` 统一返回

## 8. 测试

- [x] 8.1 `lifecycle_test.go`：完整状态机转移矩阵
- [x] 8.2 `crud_handler_test.go`：
  - 创建 → name 唯一性
  - PATCH visibility 非 Admin 403
  - 软删后列表不可见
- [x] 8.3 `duplicate_test.go`：
  - 关联表复制正确
  - 不复制 runs / memories
- [x] 8.4 `import_export_test.go`：
  - export → import 同名报错
  - skills 不存在 → 422 + 列出未匹配项

## 9. 集成测试

- [x] 9.1 testcontainers PG：
  - 完整 CRUD + 状态机
  - 软删 → restore 路径
- [x] 9.2 模拟 Plugin / Model proposal 的 stub，验证 hook 调用顺序

## 10. 文档

- [x] 10.1 README 添加 Agent CRUD 端点表
- [x] 10.2 docs/agent-lifecycle.md：状态机图 + 转移规则
