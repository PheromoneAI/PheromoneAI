# agent-platform Specification

## Purpose

pheromoneai 的核心能力：Agent CRUD、生命周期管理（draft → published → disabled → archived）、外部 API 凭证（Bearer Token / AK/SK HMAC）、沙盒测试、复制/导入导出/软删除。Agent 必须挂在 Team 下，由 Team 持有所有权。

详细背景见 `docs/design/11-agent-platform.md` 和需求规格书 §4 "Agent 生命周期与配置"。**渠道对接（飞书/钉钉/企微）延后到 v0.2，本 spec 不覆盖**（见 D15）。
## Requirements
### Requirement: Agent 数据模型

系统 SHALL 使用 `agents` 表存储 Agent 配置，所有字段语义须与 `docs/design/08-database-schema.md § 8.3.1` 一致。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| agent_id | VARCHAR(64) | 是 | 主键，如 `agent-3f2a1b8c` |
| name | VARCHAR(128) | 是 | Team 内唯一，URL 路径用 |
| description | TEXT | 否 | 描述 |
| soul | TEXT | 否 | SOUL.md 全文（系统 Prompt） |
| avatar | VARCHAR(512) | 否 | 头像 URL |
| model_name | VARCHAR(128) | 否 | 指向 `team_models.id`，null = 用 Team 默认模型 |
| tool_groups | JSONB | 否 | null=全部, [], ["web"] |
| thinking_enabled | BOOLEAN | 否 | 默认 TRUE |
| reasoning_effort | VARCHAR(10) | 否 | low / medium / high，默认 medium |
| status | VARCHAR(16) | 是 | draft / published / disabled / archived，默认 draft |
| team_id | VARCHAR(64) | 是 | 外键，REFERENCES teams(team_id) |
| visibility | VARCHAR(16) | 是 | private / public，默认 private |
| subagent_enabled | BOOLEAN | 否 | 默认 TRUE |
| max_concurrent_subagents | INTEGER | 否 | 默认 3 |
| extra_config | JSONB | 否 | 扩展配置（温度、max_tokens 等覆盖默认） |
| created_by | VARCHAR(64) | 是 | 创建者 user_id（仅审计） |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |
| deleted_at | TIMESTAMPTZ | 否 | 软删除时间戳 |

约束：`UNIQUE (team_id, name) WHERE deleted_at IS NULL`。

索引：
- `ix_agents_team(team_id)`
- `ix_agents_status(status) WHERE status = 'published'`
- `ix_agents_visibility(visibility) WHERE status = 'published' AND visibility = 'public'`

#### Scenario: Agent 必须挂在 Team 下

- **WHEN** 任何方式创建 Agent
- **THEN** `team_id` 字段 SHALL 非空
- **AND** 不允许游离的"个人 Agent"

#### Scenario: Team 内 name 唯一

- **WHEN** 同 Team 内已有 Agent 名为 "rewriter"
- **AND** 尝试再创建一个 name="rewriter" 的 Agent
- **THEN** 数据库唯一约束触发，API 返回 409 Conflict
- **AND** 错误码 `agent_name_taken`

---

### Requirement: Agent 生命周期

系统 SHALL 支持 Agent 状态机 `draft → published → disabled → archived → deleted(软删)`，各状态行为：

| 状态 | 可见 | API | A2A | 备注 |
|------|:----:|:---:|:---:|------|
| draft | 仅 Team 成员 | ❌ | ❌ | 配置中，仅沙盒测试可用 |
| published | 按 visibility | ✅ | ✅ | 正常服务 |
| disabled | 按 visibility | 403 | ❌ | 已停用 |
| archived | 只读 | ❌ | ❌ | 可恢复为 draft |

#### Scenario: 最简创建

- **WHEN** Team Member 调用 `POST /api/teams/{tid}/agents` 提交 `{name, soul, visibility}`
- **THEN** Agent 创建成功，status=draft
- **AND** 不要求填模型 / Skill / MCP / Tool Group（这些都可选）
- **AND** 自动在 `agent_members` 插入 `(agent_id, created_by, role='admin')`

#### Scenario: 完整配置项

- **WHEN** 创建或更新 Agent
- **THEN** 允许字段：name, description, soul, avatar, visibility, model_name, tool_groups, skills（关联表）, mcp_servers（关联表）, thinking_enabled, reasoning_effort, subagent_enabled, max_concurrent_subagents, extra_config, fallback_model_name（v0.1 可选）

#### Scenario: 能力加载默认逻辑

- **WHEN** Worker 加载 Agent 时遇到字段为 null
- **THEN**：
  - `tool_groups = null` → 使用所有已注册 Tool Group
  - `skills = null` → 通过 `agent_skills` 关联表加载所有显式关联的 Skill（无关联即为空）
  - `mcp_servers = null` → 通过 `agent_mcp_servers` 关联表加载（同上）

#### Scenario: 发布动作

- **WHEN** Agent Admin/Write 或 Team Owner 调用 `POST /api/agents/{name}/publish`
- **AND** Agent 当前 status = draft
- **THEN** 系统校验：
  1. `soul` 非空
  2. `model_name` 引用有效（如指定则该 `team_models` 行存在且 enabled）
- **AND** 校验通过后：
  - status → published
  - 若该 Agent 尚未生成 AK/SK，自动生成（见下）
  - 自动生成默认 Bearer Token 一条（响应一次性返回完整 token）
  - Agent 在 A2A discover 接口可见

#### Scenario: 发布校验失败

- **WHEN** 调用 publish 但 soul 为空
- **THEN** 返回 422 Unprocessable Entity，错误码 `soul_required`

#### Scenario: 停用

- **WHEN** 调用 `POST /api/agents/{name}/disable`
- **AND** 当前 status = published
- **THEN** status → disabled
- **AND** 后续外部 API 调用返回 `403 agent_disabled`
- **AND** A2A `discover_agents` 不再列出此 Agent
- **AND** 已在进行的 run 不受影响（继续执行完）

#### Scenario: 归档

- **WHEN** Agent Admin 调用 `POST /api/agents/{name}/archive`
- **THEN** status → archived
- **AND** 不可再运行（API 403，A2A 不可见）
- **AND** 可调用 `POST /api/agents/{name}/restore` 恢复为 draft

---

### Requirement: 最终权限规则

系统 SHALL 按 `team-rbac` spec 的双层 RBAC 矩阵对所有 Agent 操作进行权限校验，最终权限 = Team 角色 ∩ Agent 角色（Team Owner 例外，无视 Agent 级 RBAC）。

具体到本 spec，系统 SHALL 在以下端点前置 RBAC 中间件：

| 操作 | 要求 |
|------|------|
| 创建 Agent | Team Member 以上 |
| 查看 / 列表 / 日志 | Agent Read 以上 或 Team Owner |
| 沙盒测试 / 改配置 | Agent Write 以上 或 Team Owner |
| 发布 / 停用 / 归档 / 改可见性 / 凭证管理 / 删除 | Agent Admin 或 Team Owner |
| 跨 Team 移交 | 平台 Admin |

#### Scenario: 权限校验生效位置

- **GIVEN** 所有 `/api/agents/{name}/*` 路由
- **WHEN** 请求经过 RBAC 中间件
- **THEN** 中间件按以上矩阵校验，未通过返回 403

---

### Requirement: Bearer Token 凭证

系统 SHALL 为已发布 Agent 提供 Bearer Token 凭证，使用 `agent_api_tokens` 表存储，明文 token 仅创建时返回一次，存储 SHA-256 哈希。

#### Scenario: 创建 Token

- **WHEN** Agent Admin POST `/api/agents/{name}/tokens` 提交 `{name, scopes?, expires_at?}`
- **THEN** 系统生成 32 字节随机 token，格式 `agt-{base62}`（约 44 字符）
- **AND** 计算 `token_hash = SHA-256(token)`，存入 `agent_api_tokens`
- **AND** 仅在响应 body 中返回一次完整 `token`，并附警示 `display_once: true`
- **AND** `token_prefix = token[:8]`（前 8 字符存表，方便用户辨识）

#### Scenario: Token 列表不返回明文

- **WHEN** 调用 `GET /api/agents/{name}/tokens`
- **THEN** 返回数组，每项含 `id`、`name`、`token_prefix`、`scopes`、`created_at`、`last_used_at`、`expires_at`
- **AND** 不返回完整 token 或 token_hash

#### Scenario: 吊销 Token

- **WHEN** Agent Admin DELETE `/api/agents/{name}/tokens/{id}`
- **THEN** 更新 `agent_api_tokens.revoked_at = NOW()`
- **AND** 此后任何带该 token 的外部 API 调用返回 401

#### Scenario: 外部认证流程

- **WHEN** 外部请求到 `/api/v1/agents/{id}/*` 带 `Authorization: Bearer agt-xxx`
- **THEN** Gateway 取 SHA-256(token)
- **AND** SELECT FROM `agent_api_tokens` WHERE `token_hash=?` AND `revoked_at IS NULL` AND `(expires_at IS NULL OR expires_at > NOW())`
- **AND** 命中且 `agent_id` 与 URL 中 `agent_id` 匹配则放行
- **AND** 异步更新 `last_used_at = NOW()`

---

### Requirement: AK/SK HMAC 凭证

系统 SHALL 在 Agent 首次 publish 时自动生成 AK/SK 对，AK 明文存于 `agents.access_key`，SK 加密存于 `agents.secret_key_encrypted`，SK 仅生成/重置时返回一次。

#### Scenario: 自动生成

- **WHEN** Agent 首次 publish 且 `access_key IS NULL`
- **THEN** 生成：
  - `access_key`：`AK-{8字节随机 hex}`
  - `secret_key`：32 字节随机串
- **AND** 写入 `agents.access_key` 明文 + `agents.secret_key_encrypted`（AES-256-GCM）
- **AND** 在 publish 响应中一次性返回完整 SK，附 `display_once: true`

#### Scenario: 查看 AK

- **WHEN** Agent Admin GET `/api/agents/{name}/access-key`
- **THEN** 返回 `{access_key: "AK-xxx", has_secret: true, created_at, last_rotated_at}`
- **AND** 不返回 SK

#### Scenario: 二次验证后查看 SK

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reveal` 带 `password` 或 OTP（v0.1 接受 JWT 二次验证，body 重新输入 user 密码或最近 OIDC 刷新）
- **THEN** 二次验证通过后返回完整 SK
- **AND** 日志记录该次解密操作（user_id、IP、时间）

#### Scenario: 重置 AK/SK

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reset`
- **THEN** 生成新 AK/SK
- **AND** 旧 SK 立即失效（即使其他客户端正在使用）
- **AND** 响应一次性返回新 SK
- **AND** 写审计日志

#### Scenario: HMAC 签名验证

- **WHEN** 外部请求到 `/api/v1/agents/{id}/*` 带：
  - `X-Agent-Id`
  - `X-Timestamp`（Unix 秒）
  - `X-Nonce`（请求唯一标识）
  - `X-Signature`
- **THEN** Gateway：
  1. 校验 `X-Timestamp` 与服务端时间差 ≤ 5 分钟
  2. 校验 `X-Nonce` 在 5 分钟内未重复（Redis SET 记录）
  3. 查 Agent 的 `access_key` 和解密后的 SK
  4. 计算 `expected = HMAC-SHA256(body + timestamp + nonce, sk)`，base64 编码
  5. `X-Signature == expected` 则放行
- **AND** 任一步失败返回 401，错误码 `signature_invalid`

#### Scenario: 凭证认证优先级

- **WHEN** 外部请求同时携带 Bearer 和 HMAC 头
- **THEN** 优先 Bearer Token 验证
- **AND** Bearer 通过则放行，不再检查 HMAC

---

### Requirement: 外部调用 API

系统 SHALL 在 `/api/v1/agents/{id}/*` 暴露三个外部端点，独立于内部 `/api/` 路由。

| 方法 | 端点 | 说明 |
|------|------|------|
| `POST` | `/api/v1/agents/{id}/runs/stream` | 流式执行（SSE） |
| `POST` | `/api/v1/agents/{id}/runs/wait` | 同步执行（等待最终结果） |
| `GET` | `/api/v1/agents/{id}/runs/{rid}` | 查 run 状态与结果 |

#### Scenario: 流式执行

- **WHEN** 外部 POST `/api/v1/agents/{id}/runs/stream`，body `{input: [...], thread_id?: ...}`
- **AND** 认证通过
- **THEN** Gateway：
  1. 校验 Agent status=published
  2. 插入 `runs` 行，`status=pending`
  3. 升级 HTTP 为 SSE
  4. 订阅 Redis Stream / Pub/Sub，转发 token / thinking / tool_call 等事件
  5. 收到 `end` 事件后关闭连接

#### Scenario: 同步执行

- **WHEN** 外部 POST `/api/v1/agents/{id}/runs/wait`，body 同上
- **AND** 认证通过
- **THEN** Gateway 插入 run、阻塞等待 Worker 完成（最多 5 分钟）
- **AND** 返回 200，body 含 `{run_id, output, usage}`
- **AND** 超时返回 504，错误码 `run_timeout`

#### Scenario: 查询状态

- **WHEN** 外部 GET `/api/v1/agents/{id}/runs/{rid}`
- **AND** 认证通过
- **THEN** 返回 run 当前 status、output（如完成）、usage、error

---

### Requirement: 沙盒测试

系统 SHALL 在 Agent 详情页"测试" Tab 提供内嵌聊天沙盒，与生产隔离、不消耗配额。

#### Scenario: 沙盒端点

- **WHEN** Agent Write 以上调用 `POST /api/agents/{name}/sandbox/runs/stream`
- **THEN** 用 JWT 认证（不需要 AK/SK）
- **AND** Gateway 插入 run，`metadata_json` 含 `{"sandbox": true}`
- **AND** thread_id 走独立前缀 `sandbox-{agent_id}-{user_id}-{random}`
- **AND** 该 run 不计入 `rate-limit-quota` 配额、不出现在日志统计

#### Scenario: draft 状态可沙盒测试

- **WHEN** Agent status=draft
- **THEN** 沙盒端点正常工作
- **AND** 外部 `/api/v1/` 端点返回 403（status 限制）

#### Scenario: 沙盒不影响生产记忆

- **WHEN** 沙盒 run 触发记忆提取
- **THEN** 写入 `agent_memories` 时 `uid` 走调用者的 `user_id`
- **AND** 不写入生产用户的记忆库

---

### Requirement: Agent 复制

系统 SHALL 支持同 Team 内 Agent 配置复制，目标 status=draft，不带记忆和凭证。

#### Scenario: 复制配置

- **WHEN** Agent Admin POST `/api/agents/{name}/duplicate`，body `{new_name}`
- **THEN** 新建 Agent，复制：SOUL、模型选择（`model_name`）、tool_groups、skills 关联、mcp_servers 关联、thinking_enabled、reasoning_effort、extra_config
- **AND** 不复制：runs 历史、agent_memories、AK/SK、agent_api_tokens、agent_channels
- **AND** 新 Agent status=draft，需重新 publish 才能拿到新凭证
- **AND** `created_by = 当前 user_id`

#### Scenario: 跨 Team 复制 v0.1 不支持

- **WHEN** 跨 Team 复制请求
- **THEN** v0.1 返回 501 Not Implemented，错误码 `cross_team_duplicate_not_supported`

---

### Requirement: Agent 导入导出

系统 SHALL 支持 JSON 格式导入导出，Skill / MCP 引用保留为 ID，导入时需目标 Team 有对应 Skill / MCP。

#### Scenario: 导出

- **WHEN** Agent Read 以上调用 `GET /api/agents/{name}/export`
- **THEN** 返回 JSON：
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
  "extra_config": {...}
}
```
- **AND** 不导出凭证、记忆、历史

#### Scenario: 导入

- **WHEN** Team Member 调用 `POST /api/teams/{tid}/agents/import` 上传 JSON
- **THEN** 系统校验：
  - `name` 在 Team 内唯一
  - 所有 `skills[].name` 在 `skills_registry` 中存在且 enabled
  - 所有 `mcp_servers[].name` 在 `mcp_servers` 中存在且 enabled
  - `model.provider + model_name` 在该 Team 的 `team_models` 中有匹配
- **AND** 校验通过后插入 Agent，status=draft
- **AND** 校验失败时 422 返回未匹配项列表

---

### Requirement: 软删除与定时清理

系统 SHALL 实现 GitLab 风格的软删除：标记删除 → N 天可恢复 → 超时后彻底清理。

#### Scenario: 软删除

- **WHEN** Agent Admin DELETE `/api/agents/{name}`
- **THEN** 更新 `agents.deleted_at = NOW()`
- **AND** Agent 立即在所有列表和详情接口不可见（按 `WHERE deleted_at IS NULL` 过滤）
- **AND** 外部 API 返回 404
- **AND** A2A 不可发现

#### Scenario: 恢复

- **WHEN** 在保留期（默认 30 天，可配 `company_config.agent_delete_retention_days`）内
- **AND** Team Admin POST `/api/teams/{tid}/agents/{agent_id}/restore`
- **THEN** 置 `deleted_at = NULL`，status 恢复为软删前的状态（默认 `disabled`）

#### Scenario: 定时彻底清理

- **WHEN** CronJob 每日运行
- **THEN** SELECT WHERE `deleted_at < NOW() - INTERVAL '30 days'`
- **AND** 对每条记录在事务内：
  - 删除 `runs` 历史
  - 删除 `agent_memories`
  - 删除 `agent_api_tokens`
  - 删除 `agent_channels`、`agent_skills`、`agent_mcp_servers` 关联
  - 删除 `agents` 行（物理删除）
- **AND** 操作写审计日志

---

### Requirement: 内部 API 端点

系统 SHALL 提供以下内部管理 API（JWT 鉴权 + Team/Agent RBAC）：

#### Scenario: Agent CRUD

- `GET /api/teams/{tid}/agents` — 列出 Team 下 Agent（Team Member 以上）
- `POST /api/teams/{tid}/agents` — 创建 Agent（Team Member）
- `GET /api/agents/{name}` — Agent 详情（Agent Read 或 Team Owner）
- `PATCH /api/agents/{name}` — 更新配置（Agent Write 或 Team Owner）
- `DELETE /api/agents/{name}` — 软删除（Agent Admin 或 Team Owner）

#### Scenario: 生命周期

- `POST /api/agents/{name}/publish`
- `POST /api/agents/{name}/disable`
- `POST /api/agents/{name}/archive`
- `POST /api/agents/{name}/restore`

#### Scenario: 凭证管理

- `GET/POST/DELETE /api/agents/{name}/tokens[/{id}]`
- `GET /api/agents/{name}/access-key`
- `POST /api/agents/{name}/access-key/reveal`
- `POST /api/agents/{name}/access-key/reset`

#### Scenario: 复制/导入导出

- `POST /api/agents/{name}/duplicate`
- `GET /api/agents/{name}/export`
- `POST /api/teams/{tid}/agents/import`

---

### Requirement: Agent 列表过滤与排序

系统 SHALL 在 Agent 列表端点支持按状态、可见性、关键词过滤，按更新时间倒序默认。

#### Scenario: 默认列表

- **WHEN** `GET /api/teams/{tid}/agents`
- **THEN** 返回该 Team 下所有 `deleted_at IS NULL` 的 Agent
- **AND** 按 `updated_at DESC` 排序，分页（默认 `page=1, page_size=20`）

#### Scenario: 状态过滤

- **WHEN** `GET /api/teams/{tid}/agents?status=published`
- **THEN** 仅返回 status=published

#### Scenario: 关键词搜索

- **WHEN** `GET /api/teams/{tid}/agents?q=rewrite`
- **THEN** 在 `name` 和 `description` 字段做不区分大小写的 LIKE 匹配

#### Scenario: 跨 Team 公开 Agent 视图

- **WHEN** `GET /api/agents/public?team_id={other_tid}`
- **THEN** 返回其他 Team 下 visibility=public 且 status=published 的 Agent
- **AND** 不需要在该 Team 有成员关系（用于 A2A 选择目标 Agent）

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

### Requirement: Bearer Token 生成与存储

系统 SHALL 生成 32 字节随机 Bearer Token，格式 `agt-{base62}`，存储 SHA-256 哈希与前 8 字符前缀，明文仅创建时返回一次。

#### Scenario: 生成格式

- **WHEN** `credentials.GenerateBearerToken()` 调用
- **THEN** 返回 `Token` 字符串以 `agt-` 开头，主体为 base62 编码的 32 字节随机
- **AND** `TokenHash` 为 `SHA-256(Token)` 的 hex 编码（64 字符）
- **AND** `TokenPrefix` 为 Token 前 8 字符

#### Scenario: 创建端点响应

- **WHEN** Agent Admin POST `/api/agents/{name}/tokens` 提交 `{name, scopes?, expires_at?}`
- **THEN** Gateway 生成 token → INSERT agent_api_tokens(token_hash, token_prefix, name, scopes, expires_at, created_by, created_at)
- **AND** 响应 201 + `{id, token, name, token_prefix, scopes, expires_at, display_once: true, warning: "..."}`
- **AND** SHALL NOT 在 DB 存储明文 token

#### Scenario: 列表脱敏

- **WHEN** GET `/api/agents/{name}/tokens`
- **THEN** 返回数组，每项含 `id, name, token_prefix, scopes, created_at, last_used_at, expires_at, revoked_at`
- **AND** SHALL NOT 包含 token 完整值或 token_hash

#### Scenario: 吊销（软删除）

- **WHEN** Agent Admin DELETE `/api/agents/{name}/tokens/{id}`
- **THEN** UPDATE agent_api_tokens SET revoked_at = NOW()
- **AND** 不物理删除（保留审计）
- **AND** 写 `slog.Info("token_revoked", agent_id, token_id, operator_user_id)`
- **AND** 此后用该 token 的外部 API 调用立即 401

### Requirement: AK/SK 生成与加密存储

系统 SHALL 在 Agent 首次 publish 自动生成 AK/SK，AK 明文存 `agents.access_key`，SK AES-256-GCM 加密存 `agents.secret_key_encrypted`。

#### Scenario: 首次 publish 触发

- **GIVEN** Agent.access_key IS NULL
- **WHEN** publish handler 调用 `credentials.OnFirstPublish(ctx, tx, agent_id)`
- **THEN** 生成 AK (`AK-{8字节 hex}`，19 字符) + SK (32 字节随机的 base62 编码)
- **AND** 同事务内 UPDATE agents SET access_key=$ak, secret_key_encrypted=Encrypt($sk)
- **AND** 同事务 INSERT agent_api_tokens 一条默认 Bearer Token (name="default", scopes=null, expires_at=null)
- **AND** 返回 SK 明文 + Bearer 明文给 publish handler

#### Scenario: publish 响应携带明文

- **WHEN** Agent 首次 publish 成功
- **THEN** AgentResponse body 含 `secret_key` (SK 明文) + `default_bearer_token` (Bearer 明文)
- **AND** body 含 `display_once: true` 与 警示文字
- **AND** 后续 publish（status disabled → published）不再生成新凭证、响应不含这两个字段

#### Scenario: 重置 AK/SK

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reset`
- **THEN** 生成新 AK/SK，UPDATE agents
- **AND** `last_rotated_at = NOW()`
- **AND** 响应一次性返回新 SK + `display_once: true`
- **AND** 写 `slog.Warn("aksk_reset", agent_id, operator_user_id, ip)` (WARN 级以便接告警)

### Requirement: SK 二次验证

系统 SHALL 在查看 SK（reveal）前要求二次验证，通过短期 verification_token（5 分钟，Redis 存储，一次性）实现。

#### Scenario: 生成 verification_token

- **WHEN** 用户 POST `/api/auth/verification-token`
- **AND** 已通过最近 1 分钟内 OIDC 重新签发的 JWT 验证（前端使用 `prompt=login` 重新走流程）
- **THEN** Gateway 生成 verification_token（32 字节 hex），SETEX Redis `verify:{user_id}:{token}` 300 秒
- **AND** 返回 `{verification_token}`

#### Scenario: reveal SK 成功

- **WHEN** Agent Admin POST `/api/agents/{name}/access-key/reveal` body `{verification_token}`
- **AND** Redis 中存在该 token 且 owner = 当前 user_id
- **THEN** Gateway DEL 该 Redis key（一次性使用）
- **AND** 解密 secret_key_encrypted 返回完整 SK
- **AND** 写 `slog.Info("sk_revealed", agent_id, user_id, ip, user_agent)`

#### Scenario: verification_token 缺失或过期

- **WHEN** body 不含 verification_token 或 Redis 中不存在
- **THEN** 返回 401 `verification_required`
- **AND** 不解密 SK / 不写审计日志

#### Scenario: verification_token 被复用

- **WHEN** 同一 verification_token 第二次提交
- **THEN** 第一次后已 DEL，第二次查 Redis 返回 nil → 401 `verification_required`

### Requirement: 外部认证中间件

系统 SHALL 提供 `Authenticator.AuthMiddleware()`，按 Bearer 优先、HMAC 回落 的顺序校验外部请求，校验失败统一返回 401。

#### Scenario: Bearer 通过

- **WHEN** 外部请求 header `Authorization: Bearer agt-xxx`
- **THEN** 中间件计算 SHA-256(token)
- **AND** SELECT agent_api_tokens WHERE token_hash=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())
- **AND** 命中 → set ctx 中 agent_id + scopes，异步更新 last_used_at
- **AND** 不再进行 HMAC 校验

#### Scenario: Bearer 失败回落 HMAC

- **WHEN** 请求无 Authorization header 或 Bearer 校验未命中
- **AND** header 同时含 `X-Agent-Id`、`X-Timestamp`、`X-Nonce`、`X-Signature`
- **THEN** 中间件进入 HMAC 流程

#### Scenario: HMAC 时间戳校验

- **WHEN** 当前服务端时间与 X-Timestamp（Unix 秒）差 > 300 秒
- **THEN** 返回 401，错误码 `timestamp_drift`

#### Scenario: HMAC nonce 防重放

- **WHEN** HMAC 校验进行到 nonce 检查
- **THEN** 执行 Redis `SET nonce:{agent_id}:{nonce} 1 NX EX 300`
- **AND** 返回 `nil`（已存在）→ 401 `nonce_reused`
- **AND** 返回 `OK` → 继续

#### Scenario: HMAC 签名验证

- **WHEN** nonce 通过
- **THEN** SELECT agents WHERE access_key=$ak，解密 secret_key_encrypted 得到 SK
- **AND** 计算 `expected = base64(HMAC-SHA256(body + "\n" + timestamp + "\n" + nonce, SK))`
- **AND** `X-Signature == expected` → 设置 ctx 通过
- **AND** 否则 → 401 `signature_invalid`

#### Scenario: URL 中 agent_id 不一致

- **WHEN** URL 路径含 `/api/v1/agents/{path_agent_id}/...`
- **AND** 认证通过的 token / AK 关联的 agent_id ≠ path_agent_id
- **THEN** 返回 403 `agent_mismatch`

#### Scenario: Agent 状态非 published

- **WHEN** 认证通过但目标 Agent.status ∈ {draft, disabled, archived} 或已软删
- **THEN** 返回 403 `agent_disabled`（统一错误码，不暴露具体状态）

#### Scenario: 双重凭证忽略 HMAC

- **WHEN** 请求同时含合法 Bearer 与 HMAC 头
- **THEN** 仅校验 Bearer，HMAC 头被忽略
- **AND** 不消耗 Redis nonce（因为根本未进入 HMAC 流程）

### Requirement: last_used_at 异步更新

系统 SHALL 在 Bearer 验证命中后异步批量更新 `agent_api_tokens.last_used_at`，避免每次请求触发同步写入。

#### Scenario: 批量更新

- **WHEN** Bearer 命中
- **THEN** 中间件将 `(token_id, now)` 推入内存队列
- **AND** 后台 goroutine 每 5 秒批量 UPDATE
- **AND** 不阻塞当前请求

#### Scenario: 进程退出丢失容忍

- **WHEN** Gateway 进程被 SIGTERM
- **THEN** Graceful shutdown 期间尽力刷盘剩余队列（最多等 2 秒）
- **AND** 仍可能丢失最近 5 秒内的 last_used_at 更新，业务可接受

### Requirement: OnFirstPublish 事务集成

系统 SHALL 让 `credentials.OnFirstPublish` 接受 `tx` 参数，与 `add-agent-crud-lifecycle` 的 publish handler 在同一 PG 事务内执行，避免 status=published 但凭证未生成的中间态。

#### Scenario: 事务一致性

- **GIVEN** publish handler 开启事务 tx
- **WHEN** 检测到 access_key IS NULL（首次发布）
- **THEN** 调用 `credentials.OnFirstPublish(ctx, tx, agent_id)` 传入 tx
- **AND** 函数内所有 SQL 用此 tx
- **AND** publish handler 在 status update 完成后 commit
- **AND** 任一步失败回滚整个事务，包括 status 改动与凭证写入

### Requirement: 凭证操作审计日志

系统 SHALL 在凭证 reset / reveal / revoke 操作后写结构化审计日志，包含操作人 / IP / UA，但 SHALL NOT 包含 SK / Token 明文或片段。

#### Scenario: reset 写 WARN

- **WHEN** AK/SK 重置成功
- **THEN** `slog.Warn("aksk_reset", agent_id, operator_user_id, ip, user_agent)`
- **AND** SHALL NOT 含 SK 任何字符
- **AND** WARN 级别便于 Loki 告警规则匹配

#### Scenario: reveal 写 INFO

- **WHEN** SK reveal 成功
- **THEN** `slog.Info("sk_revealed", agent_id, operator_user_id, ip, user_agent)`

#### Scenario: revoke 写 INFO

- **WHEN** Bearer Token 吊销
- **THEN** `slog.Info("token_revoked", agent_id, token_id, operator_user_id)`

### Requirement: 错误码集合

系统 SHALL 在外部认证子域使用统一错误码：

#### Scenario: 错误码表

- **WHEN** 外部认证失败
- **THEN** 错误码 ∈ 下列集合：
  - `unauthorized` (401) — 通用未认证
  - `signature_invalid` (401)
  - `nonce_reused` (401)
  - `timestamp_drift` (401)
  - `verification_required` (401)
  - `agent_mismatch` (403)
  - `agent_disabled` (403)
  - `token_not_found` (404)
- **AND** 响应 body 不暴露具体校验失败原因（避免攻击者通过试错推断）
- **AND** 401 / 403 错误信息统一含 `error`, `message`, `trace_id` 三字段

### Requirement: 外部 API 路由组装配

系统 SHALL 在 Gateway 暴露 `/api/v1` 路由组，中间件链按 `限流（占位）→ Authenticator → handler` 顺序装配，与内部 `/api/` 路由独立。

#### Scenario: 路由组隔离

- **WHEN** 请求路径以 `/api/v1/agents/...` 开头
- **THEN** 经过外部认证中间件（Bearer / HMAC）
- **AND** 不经过内部 JWT 鉴权（OIDC 会话）

#### Scenario: 中间件链

- **WHEN** 外部请求进入 `/api/v1` 路由组
- **THEN** 依次执行：
  1. 限流中间件（v0.1 占位 passthrough，由 `add-rate-limit-quota` 替换）
  2. Authenticator（来自 `add-agent-credentials`）
  3. handler

#### Scenario: 内部路由不受影响

- **WHEN** 请求路径以 `/api/teams/...` 或 `/api/agents/...`（不含 /v1）开头
- **THEN** 走原有 JWT 鉴权链，本 proposal 不修改

### Requirement: runs 表写入与 metadata_json 填充

系统 SHALL 在 stream / wait 入口写一行 `runs` 表（status=pending），并填充 `metadata_json` 含来源 / 客户端信息 / 认证方法。

#### Scenario: CreateRun 字段

- **WHEN** 外部端点接收到合法请求
- **THEN** INSERT runs 行：
  - `run_id` = `"run-" + nanoid(12)`
  - `agent_id` = URL 路径中的 agent_id
  - `thread_id` = body 中 thread_id 或自动生成 `"external-" + agent_id + "-" + nanoid(12)`
  - `status` = `"pending"`
  - `input_json` = body.input 序列化
  - `metadata_json` = `{"source":"external_api", "client_ip":..., "client_ua":..., "auth_method":"bearer"|"hmac"}`
  - `created_at` = NOW()

#### Scenario: thread_id 默认值

- **WHEN** body 不含 `thread_id` 字段或为空字符串
- **THEN** 自动生成 `"external-" + agent_id + "-" + nanoid(12)`
- **AND** 不复用历史 thread

#### Scenario: metadata_json 防注入

- **WHEN** body 携带 `metadata` 字段
- **THEN** 该字段被忽略
- **AND** Gateway 仅写入服务端生成的 metadata（避免客户端伪装 source / client_ip）

#### Scenario: client_ip 取值

- **WHEN** 请求经过 K8s ingress 或反向代理
- **THEN** Gateway 从 X-Forwarded-For 取最后一跳作为 client_ip
- **AND** 直连场景使用 RemoteAddr

### Requirement: Agent 状态校验

系统 SHALL 在 CreateRun 前调用 `agent.RequirePublished(ctx, store, agent_id)` 二次校验 Agent 状态，避免 disabled / archived / 软删 Agent 被外部 API 调用。

#### Scenario: status=published 放行

- **WHEN** Agent.status = "published" 且 deleted_at IS NULL
- **THEN** CreateRun 继续

#### Scenario: status=draft / disabled / archived

- **WHEN** Agent.status ∈ {draft, disabled, archived}
- **THEN** 返回 403 `agent_disabled`
- **AND** 不写 runs 行

#### Scenario: 已软删

- **WHEN** Agent.deleted_at IS NOT NULL
- **THEN** 返回 404 `agent_not_found`
- **AND** 与 `disabled` 区分以便客户端日志诊断

### Requirement: POST /runs/stream 占位行为

系统 SHALL 在 v0.1 完整实现阶段将外部 `/api/v1/agents/{id}/runs/stream` SSE 端点接通 Redis Stream 订阅，发送 pending 事件后转发实时事件直至 end，并支持 `Last-Event-ID` 重连。

#### Scenario: SSE 响应头

- **WHEN** 端点开始响应
- **THEN** 响应头包含：
  - `Content-Type: text/event-stream`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`

#### Scenario: pending → 实时事件 → end

- **WHEN** 认证通过且写 runs 成功
- **THEN** 立即发送 `event: pending\ndata: {"run_id":"run-xxx"}\n\n`
- **AND** 订阅 `streambridge.Subscriber.Subscribe(ctx, run_id, "")`
- **AND** 收到事件按 `FormatSSEFrame` 序列化后写入响应并 Flush
- **AND** 收到 end 事件后写入 end 帧后关闭连接

#### Scenario: Last-Event-ID 重连续传

- **WHEN** 浏览器重连请求带 header `Last-Event-ID: 0-5`
- **THEN** Gateway 调 `Subscribe(ctx, run_id, "0-5")`
- **AND** 仅推送 entry_id > "0-5" 的事件
- **AND** 不重发 0-5 自身

#### Scenario: Stream 过期 410

- **WHEN** Last-Event-ID 不在 Stream 范围内（已 TTL 过期）
- **THEN** Subscribe 返回 `ErrEventLogExpired`
- **AND** Gateway 在升级 SSE 前返回 410 `event_log_expired`，body 标准 JSON
- **AND** 客户端 fallback REST `GET /runs/{rid}`

#### Scenario: 心跳保活

- **WHEN** SSE 连接建立后
- **THEN** Gateway 每 15s 发送 `: heartbeat\n\n` SSE 注释行
- **AND** EventSource 客户端 onmessage 不会被触发

#### Scenario: 客户端断连立即清理

- **WHEN** ctx.Done()
- **THEN** 取消 Subscriber 订阅
- **AND** handler 立即返回
- **AND** runs 行保留（Worker 仍执行）

### Requirement: POST /runs/wait 占位行为

系统 SHALL 在完整实现阶段将外部 `/api/v1/agents/{id}/runs/wait` 改用 Redis Pub/Sub 实时唤醒，监听 end 事件后立刻返回结果，最大等待 5 分钟超时返回 504。

#### Scenario: 实时唤醒返回

- **WHEN** 写 runs 成功
- **THEN** Gateway 调 `Subscribe(ctx, run_id, "")` 监听
- **AND** 收到 end 事件后从 endData 解析 status / output / usage
- **AND** 200 + JSON 返回

#### Scenario: 5 分钟超时

- **WHEN** 5 分钟内未收到 end 事件
- **THEN** 返回 504 `run_timeout`
- **AND** runs 行保留（Worker 仍可继续）

#### Scenario: 升级延迟

- **GIVEN** Phase 6 完整实现前 wait 用 1s 轮询，平均延迟 ~500ms
- **WHEN** Phase 6 部署后
- **THEN** 平均延迟降至 ~20ms（受 streambridge 微批量窗口主导）
- **AND** URL / 响应体结构不变（向后兼容）

### Requirement: GET /runs/{rid} 查询

系统 SHALL 在 `GET /api/v1/agents/{id}/runs/{rid}` 返回 run 完整状态，未命中或跨 Agent 查询返回 404。

#### Scenario: 命中返回

- **WHEN** URL `agent_id` 与 `run_id` 在 runs 表匹配且认证通过
- **THEN** 返回 200 + JSON：
  - `run_id`, `agent_id`, `thread_id`, `status`
  - `started_at`, `completed_at`（可能为 null）
  - `output_json`（status=completed 时）
  - `usage_json`（status=completed 时）
  - `error_message`（status=failed 时）

#### Scenario: 跨 Agent 查询

- **WHEN** URL agent_id 与 runs.agent_id 不一致
- **THEN** 返回 404 `run_not_found`
- **AND** SHALL NOT 返回任何 run 信息（防止枚举）

#### Scenario: 不存在

- **WHEN** run_id 不存在
- **THEN** 返回 404 `run_not_found`

### Requirement: 入参校验

系统 SHALL 在 stream / wait 入口校验 body 必含非空 input 数组，thread_id 长度合法。

#### Scenario: input 缺失

- **WHEN** body 不含 `input` 字段或为空数组
- **THEN** 返回 400 `empty_input`

#### Scenario: thread_id 长度

- **WHEN** body 含 `thread_id` 但长度 > 128 或含控制字符
- **THEN** 返回 400 `invalid_thread_id`

#### Scenario: body 大小限制

- **WHEN** body 超过全局 `MaxBodySize`（默认 10MB）
- **THEN** Gin 返回 413 `request_entity_too_large`（由 `bootstrap-http-server` 中间件处理）

### Requirement: 外部 API 错误码集合

系统 SHALL 在外部 API 子域使用统一错误码：

#### Scenario: 错误码表

- **WHEN** 外部 API 错误发生
- **THEN** 错误码 ∈ 下列集合（含 add-agent-credentials 透传的认证错误）：
  - `empty_input` (400)
  - `invalid_thread_id` (400)
  - `agent_disabled` (403)
  - `agent_not_found` (404)
  - `run_not_found` (404)
  - `run_timeout` (504)
  - 透传 401: `unauthorized` / `signature_invalid` / `nonce_reused` / `timestamp_drift` / `agent_mismatch`
- **AND** 错误响应统一 body `{error, message, trace_id}`

### Requirement: Phase 6 替换契约稳定

系统 SHALL 在占位实现升级为 Phase 6 完整实现时保持路由 URL、HTTP 状态码、错误码、响应字段结构不变，客户端无需修改。

#### Scenario: 升级后兼容

- **GIVEN** 客户端已基于占位实现集成
- **WHEN** Phase 6 部署完成
- **THEN** 同一调用：
  - 路径 / Headers / body 不变
  - stream 端点开始返回真实 token / thinking / tool_call 事件，而非仅 pending + timeout
  - wait 端点不再 5 分钟超时（除非 run 真的超时），实时返回结果
- **AND** 客户端基于 spec 编写的解析逻辑仍兼容

### Requirement: 沙盒 SSE 端点

系统 SHALL 提供 `POST /api/agents/{name}/sandbox/runs/stream`，使用 JWT 鉴权，自动写入 `metadata_json.sandbox=true` 并强制 thread_id 带 `sandbox-` 前缀，绕过 Agent published 状态校验。

#### Scenario: 端点路径与鉴权

- **GIVEN** 路径 `POST /api/agents/{name}/sandbox/runs/stream`
- **WHEN** 已登录用户访问
- **THEN** 中间件依序：登录校验 + `RequireAgentRole("admin","write")` + handler
- **AND** 不使用外部 AK/SK 或 Bearer

#### Scenario: thread_id 强制前缀

- **WHEN** body 含 `thread_id` 且不以 `sandbox-` 开头
- **THEN** 返回 400 `sandbox_thread_id_invalid`
- **AND** 不写 runs

#### Scenario: thread_id 自动生成

- **WHEN** body 未提供 `thread_id`
- **THEN** Gateway 生成 `"sandbox-" + agent_id + "-" + user_id + "-" + nanoid(8)`
- **AND** 每次新建（不复用历史 thread）

#### Scenario: metadata 字段

- **WHEN** 写 runs 时
- **THEN** `metadata_json` 含：
  - `source: "sandbox"`
  - `sandbox: true`
  - `operator_user_id: <当前 user_id>`
  - `client_ip`, `client_ua`

#### Scenario: status 校验跳过

- **WHEN** 沙盒访问 status=draft / disabled 的 Agent
- **THEN** Gateway 不返回 403 agent_disabled
- **AND** runs 正常写入 + Worker 执行（Worker 检测 metadata.sandbox=true 后跳过 published 检查）

#### Scenario: 已软删 Agent 不允许沙盒

- **WHEN** Agent.deleted_at IS NOT NULL
- **THEN** 返回 404 `agent_not_found`（沙盒不允许访问已删 Agent）

### Requirement: 内部 join SSE 端点

系统 SHALL 提供 `GET /api/threads/{tid}/runs/{rid}/join`，使用 JWT + Agent RBAC（read 以上）鉴权，用于 Web 前端重连 / 多设备同步查看 Agent 实时输出。

#### Scenario: 鉴权链

- **WHEN** 已登录用户访问 join 端点
- **THEN** Gateway 由 run_id 反查 agent_id
- **AND** 中间件 `RequireAgentRole("admin","write","read")` 校验

#### Scenario: 续传支持

- **WHEN** 请求带 `Last-Event-ID: 0-5`
- **THEN** 同 RunStream，按 lastEventID 续传

#### Scenario: 已结束 run 立即返回 end

- **WHEN** 加入一个已 status=success/failed/cancelled 的 run
- **AND** Stream 仍在 TTL 内
- **THEN** XREAD 拉取已有事件后立刻收到 end 事件
- **AND** SSE 客户端正常关闭

#### Scenario: 已超 TTL 的 run

- **WHEN** join 一个 Stream 已过期的 run（> 1h）
- **AND** Last-Event-ID 不在 Stream
- **THEN** 返回 410 `event_log_expired`
- **AND** 客户端 fallback REST `GET /api/threads/{tid}/runs/{rid}` 获取最终结果

### Requirement: Agent 物理清理 CronJob

系统 SHALL 提供 `agent_purge` cronjob 每日扫描 30 天前软删 Agent 并物理删除（含所有关联表），单事务级联。

#### Scenario: 扫描候选

- **WHEN** cronjob 触发
- **THEN** SELECT agent_id FROM agents WHERE deleted_at < NOW() - INTERVAL '30 days' LIMIT 1000

#### Scenario: 级联删除事务

- **WHEN** 对每个候选 agent_id
- **THEN** 在单事务内依序：
  1. DELETE FROM run_events WHERE run_id IN (SELECT run_id FROM runs WHERE agent_id=$1)
  2. DELETE FROM runs WHERE agent_id=$1
  3. DELETE FROM agent_memories WHERE agent_id=$1
  4. DELETE FROM agent_api_tokens WHERE agent_id=$1
  5. DELETE FROM agent_skills WHERE agent_id=$1
  6. DELETE FROM agent_mcp_servers WHERE agent_id=$1
  7. DELETE FROM agent_members WHERE agent_id=$1
  8. DELETE FROM agent_quotas WHERE agent_id=$1
  9. DELETE FROM agents WHERE agent_id=$1

#### Scenario: 审计日志

- **WHEN** 每个 Agent 物理删除完成
- **THEN** `slog.Warn("agent_purged", agent_id, removed_runs_count, removed_memories_count)`
- **AND** metric `cronjob_agents_purged_total` += 1

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.agent_purge_after_days` 设为 60
- **THEN** SQL INTERVAL 替换为 '60 days'

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 4 * * *"`（每日凌晨 4 点）

### Requirement: Team 物理清理 CronJob

系统 SHALL 提供 `team_purge` cronjob 每日扫描 30 天前软删 Team 物理删除（CASCADE 自动清 team_members）；前提是 Team 下无未软删 Agent（由 agent_purge 先跑保证）。

#### Scenario: 扫描 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM teams
WHERE deleted_at < NOW() - INTERVAL '30 days'
  AND NOT EXISTS (SELECT 1 FROM agents WHERE agents.team_id = teams.team_id)
RETURNING team_id;
```
- **AND** 影响行数计入 metric `cronjob_teams_purged_total`

#### Scenario: agents 行存在保护

- **WHEN** 某 Team 软删超 30 天但其下仍有 agents 行（未被 agent_purge 物理清）
- **THEN** SQL NOT EXISTS 命中 → 不删除
- **AND** 等下一次 cronjob 重试

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"15 4 * * *"`（每日凌晨 4:15，agent_purge 之后）

