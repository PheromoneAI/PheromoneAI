# Change: Agent CRUD 与生命周期

## Why

`agent-platform` spec 已定义 Agent 表结构、状态机（draft → published → disabled → archived）、复制 / 导入导出 / 软删除等行为。schema 已建好（`add-schema-agents` 的 `agents` 表）。本 proposal 实现内部管理 API：

1. Agent CRUD handler（创建 / 列表 / 详情 / 改配置 / 软删除）
2. 生命周期端点（publish / disable / archive / restore）
3. 复制 / 导入导出端点
4. Team 内 Agent 列表替换 `add-team-management` 的占位实现

这是 Phase 5 沙盒测试的前置：没有 Agent 就没法跑 run。本 proposal **不**实现外部 API（`/api/v1/*`，由 `add-agent-external-api`）与凭证管理（由 `add-agent-credentials`），保持每个 proposal 单一职责。

## What Changes

- 新增 `internal/agent` 包：Agent 业务模型 + DTO + 状态机
- 新增 handler 模块：
  - `POST /api/teams/{tid}/agents` — 创建（Team Member）
  - `GET /api/teams/{tid}/agents` — 列表（替换 add-team-management 的占位）
  - `GET /api/agents/{name}` — 详情（Agent Read 或 Team Owner）
  - `PATCH /api/agents/{name}` — 更新配置（Agent Write）
  - `DELETE /api/agents/{name}` — 软删除（Agent Admin）
  - `POST /api/agents/{name}/publish|disable|archive|restore`
  - `POST /api/agents/{name}/duplicate`
  - `GET /api/agents/{name}/export`
  - `POST /api/teams/{tid}/agents/import`
- 创建 Agent 时事务内插入 `agent_members(admin)` 行（与 spec scenario 一致）
- 状态机实现：合法转移图 + 违法转移 409
- 列表过滤：status / 关键词 / 分页（默认按 updated_at DESC）
- 跨 Team 公开 Agent 视图：`GET /api/agents/public?team_id=...`
- 写完关联表（skills / mcp_servers）后调 `loader.Invalidate(agent_id)`（接驳 `add-plugin-registry`）

## Impact

- 影响 spec：
  - `agent-platform` ADDED Requirements（CRUD handler 实现、状态机违法转移行为、列表过滤、import 校验）
  - `team-rbac` MODIFIED Requirements（更新 `add-team-management` 的 Agent 列表壳行为，替换为真实查询）
- 影响代码：
  - 新建 `internal/agent/model.go`（DTO）
  - 新建 `internal/agent/lifecycle.go`（状态机）
  - 新建 `internal/agent/handler/{crud,lifecycle,duplicate,import_export}.go`
  - 新建 `internal/store/pg/queries/agents.sql`（CRUD + 列表）
  - 修改 `internal/gateway/server.go` 注册路由
  - 修改 `add-team-management` 后续产物（占位 handler 升级为真实查询）

## Dependencies

- `add-schema-agents`（agents / agent_members 表）
- `add-team-management`（Team 已存在、Team Member 创建权限）
- `add-rbac-middleware`（RequireTeamRole / RequireAgentRole）
- `add-plugin-registry`（loader.Invalidate；agents 中 skills/mcp/tool_groups 字段写入需触发缓存失效）
- `add-model-management`（PATCH `model_name` 时校验 `team_models.id` 存在）

## Non-goals

- 不实现 AK/SK / Bearer Token（`add-agent-credentials`）
- 不实现外部 `/api/v1/*` 端点（`add-agent-external-api`）
- 不实现沙盒测试（Phase 6 `add-gateway-sse-and-sandbox`）
- 不实现跨 Team 复制（v0.1 spec 已明确 501）
- 不实现 30 天后定时清理（Phase 10 `add-cronjobs-and-cleanup`）
- 不实现 fallback_model_name 自动切换逻辑（仅存储字段，Worker 自由实现）
- 不实现 Agent 版本管理（v0.2）
