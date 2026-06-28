# agent-platform Specification

## Purpose

agentmesh 的核心能力：Agent CRUD、生命周期管理（draft → published → disabled → archived）、外部 API 凭证（Bearer Token / AK/SK HMAC）、沙盒测试、复制/导入导出/软删除。Agent 必须挂在 Team 下，由 Team 持有所有权。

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
