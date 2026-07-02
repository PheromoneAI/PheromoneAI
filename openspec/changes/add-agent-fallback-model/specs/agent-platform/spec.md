## MODIFIED Requirements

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
| fallback_model_name | VARCHAR(128) | 否 | 指向 `team_models.id`，主模型重试耗尽后的备用模型，null = 不启用 fallback |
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

#### Scenario: fallback_model_name 可选

- **WHEN** 创建/更新 Agent 时未指定 `fallback_model_name`
- **THEN** 该列 SHALL 为 NULL
- **AND** Worker 视为未启用 fallback，主模型失败直接 fail run

### Requirement: publish 前置校验

系统 SHALL 在 publish 时校验 `soul` 非空、`model_name` 引用的 `team_models` 存在并 enabled，且若 `fallback_model_name` 非空则其引用的 `team_models` 行 SHALL 存在、enabled、且 `team_id` 等于该 Agent 的 `team_id`。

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

#### Scenario: fallback 模型不存在

- **WHEN** Agent.fallback_model_name 非空
- **AND** 指向不存在的 `team_models.id`
- **AND** publish
- **THEN** 返回 400 `invalid_fallback_model`
- **AND** 不修改 status

#### Scenario: fallback 模型已禁用

- **WHEN** Agent.fallback_model_name 指向的 `team_models` 行 enabled=FALSE
- **AND** publish
- **THEN** 返回 400 `invalid_fallback_model`，message 提示备用模型已禁用

#### Scenario: fallback 模型跨 Team

- **WHEN** Agent.fallback_model_name 指向的 `team_models` 行 team_id ≠ Agent.team_id
- **AND** publish
- **THEN** 返回 400 `invalid_fallback_model`
- **AND** message 提示备用模型必须属于当前 Team

#### Scenario: fallback 为 null 时允许

- **WHEN** Agent.fallback_model_name = NULL
- **AND** publish
- **THEN** 跳过 fallback 校验，publish 通过（若其他校验通过）
