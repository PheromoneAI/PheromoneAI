# Spec Delta: agent-platform

## ADDED Requirements

### Requirement: Agent 创建 Handler 事务

系统 SHALL 在 `POST /api/teams/{tid}/agents` 内单一 PG 事务完成 `agents` 与 `agent_members(admin)` 写入，任一失败整笔回滚。

#### Scenario: 事务写入

- **WHEN** Team Member 提交合法 body
- **THEN** Gateway 在事务内：
  1. INSERT agents（生成 `agent_id = "agent-" + nanoid(8)`）
  2. INSERT agent_members(agent_id, created_by, 'admin')
- **AND** 任一步失败 ROLLBACK
- **AND** 成功返回 201 + AgentResponse

#### Scenario: 默认值填充

- **WHEN** 创建 Agent 时未提供 visibility / thinking_enabled / reasoning_effort / subagent_enabled / max_concurrent_subagents
- **THEN** 数据库写入默认值：
  - visibility = "private"
  - thinking_enabled = true
  - reasoning_effort = "medium"
  - subagent_enabled = true
  - max_concurrent_subagents = 3

#### Scenario: name 重复

- **WHEN** 同 Team 内已有 deleted_at IS NULL 的同 name Agent
- **AND** 再创建同 name Agent
- **THEN** PG UNIQUE 约束触发，Gateway 捕获后返回 409 `agent_name_taken`

#### Scenario: name 非法

- **WHEN** name 为空、超过 128 字、含控制字符
- **THEN** 返回 400 `invalid_agent_name`

### Requirement: Agent 状态机非法转移

系统 SHALL 实现 Agent 状态机非法转移的统一拒绝行为，返回 409 `invalid_status_transition`，body 含 `current_status` 与 `requested_action`。

#### Scenario: archived 不可直接 publish

- **WHEN** Agent 当前 status=archived
- **AND** 调用 `POST /api/agents/{name}/publish`
- **THEN** 返回 409，body `{error:"invalid_status_transition", current_status:"archived", requested_action:"publish"}`

#### Scenario: draft 不可 disable

- **WHEN** Agent status=draft 且调用 `disable`
- **THEN** 返回 409 `invalid_status_transition`

#### Scenario: restore 仅 archived

- **WHEN** Agent status ≠ archived 且调用 `restore`
- **THEN** 返回 409 `invalid_status_transition`

#### Scenario: 合法转移成功

- **WHEN** Agent status=draft，调用 publish 且通过 publish 校验
- **THEN** status → published
- **AND** 返回 200 + AgentResponse
- **AND** 首次发布时响应 body 含 `secret_key` + `default_bearer_token` + `display_once: true`

### Requirement: publish 前置校验

系统 SHALL 在 publish 时校验 `soul` 非空且 `model_name` 引用的 `team_models` 存在并 enabled。

#### Scenario: soul 缺失

- **WHEN** publish 时 `soul` 为空字符串或 NULL
- **THEN** 返回 422 `soul_required`
- **AND** 不修改 status

#### Scenario: model 已禁用

- **WHEN** Agent.model_name 指向的 `team_models` 行 enabled=FALSE
- **AND** publish
- **THEN** 返回 422 `model_not_available`，message 提示模型已禁用

#### Scenario: model 不存在

- **WHEN** Agent.model_name 指向不存在的 `team_models.id`
- **THEN** 返回 422 `model_not_available`

#### Scenario: model 为 null 时允许

- **WHEN** Agent.model_name = NULL
- **AND** `company_config.default_model` 已配置
- **THEN** publish 通过校验（运行时按 Worker LoadModel 回退查找）

### Requirement: PATCH visibility 二次权限校验

系统 SHALL 在 `PATCH /api/agents/{name}` 内对包含 `visibility` 字段的请求二次校验调用者必须是 Agent Admin 或 Team Owner，普通 Write 返回 403。

#### Scenario: Write 改 visibility 被拒

- **WHEN** Agent Write 用户 PATCH body `{visibility: "public"}`
- **THEN** handler 返回 403 `agent_role_denied_visibility`
- **AND** 不修改 DB
- **AND** 其他字段（即使同 body 内）也不写入

#### Scenario: Admin 改 visibility 通过

- **WHEN** Agent Admin PATCH body `{visibility: "public", description: "..."}`
- **THEN** 同事务写入两个字段
- **AND** 200 + AgentResponse

### Requirement: PATCH 字段白名单

系统 SHALL 在 PATCH 端点禁止修改 `agent_id` / `team_id` / `status` / `created_by` / `deleted_at`，提交这些字段不报错但被静默忽略。

#### Scenario: 静默忽略

- **WHEN** PATCH body 含 `team_id: "team-other"` 或 `status: "published"`
- **THEN** Gateway 仅处理白名单字段，忽略其他字段
- **AND** status 仅可通过专门端点 `/publish|disable|archive|restore` 修改

### Requirement: Agent 列表过滤与分页

系统 SHALL 在 `GET /api/teams/{tid}/agents` 支持按 status / 关键词过滤，按 updated_at DESC 默认排序，返回分页结构。

#### Scenario: 默认请求

- **WHEN** GET 无任何 query 参数
- **THEN** 返回 status 全部、未软删的 Agent
- **AND** 排序 `ORDER BY updated_at DESC`
- **AND** 分页 page=1 page_size=20
- **AND** body 结构 `{items, page, page_size, total}`

#### Scenario: status 过滤

- **WHEN** `?status=published`
- **THEN** 仅返回 status=published

#### Scenario: 关键词搜索

- **WHEN** `?q=rewrite`
- **THEN** WHERE LOWER(name) LIKE LOWER('%rewrite%') OR LOWER(description) LIKE LOWER('%rewrite%')

#### Scenario: 替换占位实现

- **GIVEN** `add-team-management` 曾提供占位返回空数组
- **WHEN** 本 proposal 部署后
- **THEN** `GET /api/teams/{tid}/agents` 返回真实查询结果
- **AND** URL / 中间件 / 错误码与占位时期一致（前端无需改）

### Requirement: 跨 Team 公开 Agent 视图

系统 SHALL 提供 `GET /api/agents/public` 端点，返回平台内所有 status=published AND visibility=public 的 Agent，仅要求 JWT 鉴权。

#### Scenario: 列出全平台 public

- **WHEN** 任意已登录用户 GET `/api/agents/public`
- **THEN** 返回数组，每项含 `agent_id`、`name`、`team_id`、`team_name`、`description`、`avatar`、`updated_at`
- **AND** 不返回 SOUL / model_name / extra_config（避免泄露配置）

#### Scenario: 按 Team 过滤

- **WHEN** `?team_id=team-xxx`
- **THEN** 仅返回该 Team 下的 public Agent

### Requirement: 复制 Handler 关联表

系统 SHALL 在 `POST /api/agents/{name}/duplicate` 内复制 SOUL、模型选择、关联表（agent_skills / agent_mcp_servers），不复制凭证、记忆、历史。

#### Scenario: 复制字段清单

- **WHEN** Agent Admin duplicate
- **THEN** 复制：soul, model_name, tool_groups, thinking_enabled, reasoning_effort, subagent_enabled, max_concurrent_subagents, extra_config
- **AND** 不复制：runs, run_events, agent_memories, agent_api_tokens, agents.access_key, agents.secret_key_encrypted, agent_channels
- **AND** agent_members 仅 INSERT 当前用户 admin 行，不复制原 Agent 其他成员

#### Scenario: 关联表复制

- **WHEN** duplicate 事务内
- **THEN** `INSERT INTO agent_skills (agent_id, skill_id, load_strategy) SELECT $new_id, skill_id, load_strategy FROM agent_skills WHERE agent_id=$old_id`
- **AND** 同上对 agent_mcp_servers，保留 override_config

#### Scenario: 跨 Team 复制 501

- **WHEN** body 含 `target_team_id` 且不等于原 Team
- **THEN** 返回 501 `cross_team_duplicate_not_supported`

#### Scenario: 复制后 visibility 强制 private

- **WHEN** 复制成功
- **THEN** 新 Agent visibility=private（不继承原 Agent 的 public 状态）
- **AND** status=draft，需重新 publish

### Requirement: 导入导出协议

系统 SHALL 以 JSON 格式提供 Agent 配置导入导出，使用 `schema_version` 字段做兼容检查，引用通过 `name + version` 而非 ID。

#### Scenario: 导出格式

- **WHEN** GET `/api/agents/{name}/export`
- **THEN** 返回 JSON：
  - `schema_version: "v0.1"`
  - `name`, `soul`, `tool_groups`, `thinking_enabled`, `reasoning_effort`, `subagent_enabled`, `max_concurrent_subagents`, `extra_config`
  - `model: {provider, model_name}`（通过 JOIN team_models 拿 provider + model_name 字符串）
  - `skills: [{name, version}]`（通过 JOIN agent_skills + skills_registry）
  - `mcp_servers: [{name}]`
  - `exported_at` (RFC3339)
- **AND** 不导出 凭证 / 记忆 / runs

#### Scenario: 导出响应头

- **WHEN** export 成功
- **THEN** 响应头含 `Content-Disposition: attachment; filename="agent-{name}-export.json"`
- **AND** `Content-Type: application/json`

#### Scenario: 导入 schema_version 校验

- **WHEN** 导入 JSON `schema_version` ≠ `"v0.1"`
- **THEN** 返回 400 `invalid_export_schema`

#### Scenario: 导入未匹配引用

- **WHEN** 导入 JSON 的 skills 数组中包含目标 Team 中不存在的 Skill name
- **THEN** 返回 422 `skill_not_found`
- **AND** body 含 `unmatched: {skills: [...]}`

#### Scenario: 导入 model 匹配

- **WHEN** 导入 JSON `model: {provider:"anthropic", model_name:"claude-sonnet-4-6"}`
- **THEN** 查 `SELECT id FROM team_models WHERE team_id=$tid AND provider=? AND model_name=? AND enabled=TRUE`
- **AND** 未命中 → 422 `model_not_matched`，body 含 `unmatched: {model: {...}}`

#### Scenario: 导入成功

- **WHEN** 所有校验通过
- **THEN** 事务内：INSERT agents（status=draft, visibility=private）+ INSERT agent_members(admin) + INSERT agent_skills + INSERT agent_mcp_servers
- **AND** 返回 201 + AgentResponse

### Requirement: 软删除立即不可见

系统 SHALL 在 `DELETE /api/agents/{name}` 后让该 Agent 立即从所有列表 / 详情接口消失（按 deleted_at IS NULL 过滤），外部 API 返回 404。

#### Scenario: 删除即不可见

- **WHEN** Agent Admin DELETE
- **THEN** UPDATE agents SET deleted_at = NOW()
- **AND** `GET /api/teams/{tid}/agents` 不再列出
- **AND** `GET /api/agents/{name}` 返回 404 `agent_not_found`
- **AND** `GET /api/agents/public` 不再列出
- **AND** A2A discover 不再列出

#### Scenario: 30 天后物理清理

- **GIVEN** Phase 10 cronjob 接管
- **WHEN** `deleted_at < NOW() - INTERVAL '30 days'`
- **THEN** cronjob 物理删除（本 proposal 不实现）

### Requirement: Plugin Loader 缓存失效 hook

系统 SHALL 在 PATCH 修改 `tool_groups` 字段或专门关联端点（PUT skills / mcp_servers）后调用 `loader.Invalidate(agent_id)`，确保下一次 LoadCapabilities 重新查询。

#### Scenario: tool_groups 修改触发失效

- **WHEN** PATCH 含 `tool_groups` 字段且更新成功
- **THEN** handler 调用 `loader.Invalidate(agent_id)`
- **AND** Redis PUBLISH `agent:{agent_id}:invalidate`（Worker 多实例时跨进程失效）

#### Scenario: status 变更不触发能力缓存失效

- **WHEN** publish / disable / archive / restore
- **THEN** 不调用 loader.Invalidate（这些操作不改能力配置）
- **AND** 但 disable / archive 仍会通过 status 检查阻止外部 API 调用
