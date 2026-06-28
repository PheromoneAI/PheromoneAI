# model-management Specification

## Purpose

Team 级 LLM 模型池管理。Team Admin 维护可用模型列表（API Key、Base URL、默认参数），Agent 创建时从 Team 模型池中选择一个，密钥不下放到 Agent 配置，所有 API Key 加密存储。

详细背景见 `docs/design/04-model-management.md`。

## Requirements

### Requirement: Team 模型池数据模型

系统 SHALL 使用 `team_models` 表存储每个 Team 可用的 LLM 模型配置，API Key 字段必须加密存储。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| id | VARCHAR(64) | 是 | 主键，如 `tm_xxx` |
| team_id | VARCHAR(64) | 是 | 外键，REFERENCES teams(team_id) ON DELETE CASCADE |
| name | VARCHAR(128) | 是 | 显示名，如 "Claude Sonnet 4.6" |
| provider | VARCHAR(32) | 是 | `anthropic` / `openai` / `qwen` / `local` 等 |
| model_name | VARCHAR(128) | 是 | 调用 Provider 时传的模型字符串，如 `claude-sonnet-4-6` |
| api_base_url | VARCHAR(512) | 否 | null = Provider 默认 |
| api_key_encrypted | VARCHAR(512) | 是 | AES-256-GCM 密文 |
| default_max_tokens | INTEGER | 否 | 默认 4096 |
| default_temperature | FLOAT | 否 | 默认 0.7 |
| default_top_p | FLOAT | 否 | 默认 1.0 |
| rate_limit_per_min | INTEGER | 否 | RPM 上限，null = 不限 |
| max_tokens_per_day | BIGINT | 否 | Token/天 上限，null = 不限 |
| enabled | BOOLEAN | 是 | 默认 TRUE |
| created_by | VARCHAR(64) | 是 | 创建者 user_id |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |

索引：`ix_team_models_team(team_id)`。

#### Scenario: 创建 Team 模型表结构

- **WHEN** 系统初始化
- **THEN** 应创建 `team_models` 表，含以上字段
- **AND** `team_id` 外键 ON DELETE CASCADE 同步清理

---

### Requirement: API Key 加密存储

系统 SHALL 使用 AES-256-GCM 算法加密所有 `api_key_encrypted` 字段，加密密钥从 K8s Secret 或环境变量 `MODEL_ENCRYPTION_KEY` 加载。

#### Scenario: 写入时加密

- **WHEN** Team Admin POST `/api/teams/{tid}/models` 提交模型，body 含 `api_key` 明文
- **THEN** Gateway 用 AES-256-GCM + 服务端密钥加密 `api_key`
- **AND** 将密文（base64 编码）存入 `api_key_encrypted`
- **AND** Gateway 内存中明文密钥处理后立即清零或脱离作用域

#### Scenario: 读取时解密

- **WHEN** Worker 从 `team_models` 读取模型配置
- **THEN** Worker 用同一密钥解密 `api_key_encrypted` 得到明文
- **AND** 仅在内存中传递给 Provider 客户端
- **AND** 明文密钥 SHALL NOT 出现在任何日志、metric label、错误消息中

#### Scenario: 密钥未配置拒绝启动

- **WHEN** Worker 或 Gateway 启动检测 `MODEL_ENCRYPTION_KEY` 为空或长度不足 32 字节
- **THEN** 进程退出码 2，日志 `slog.Error("MODEL_ENCRYPTION_KEY not configured")`
- **AND** 不开放任何对外端口

#### Scenario: 列表查询不返回明文密钥

- **WHEN** 任何 API 返回模型列表或单个模型详情
- **THEN** 响应体仅包含 `api_key_preview`（如 `sk-...xxxx`，前 3 后 4 位），不返回完整明文
- **AND** `api_key_encrypted` 字段不出现在 API 响应中

---

### Requirement: Agent 仅存模型引用

系统 SHALL 在 `agents` 表通过 `model_name` 字段引用 `team_models.id`，**Agent 配置不得包含 API Key 或敏感连接参数**。

#### Scenario: 创建 Agent 时选择模型

- **WHEN** 用户创建 Agent 时下拉框选择某个模型
- **THEN** Agent 配置中 `model_name` 字段写入对应的 `team_models.id`（如 `tm_abc123`）
- **AND** 不写入 model_name 字符串、不写入 API Key

#### Scenario: Worker 加载模型

- **WHEN** Worker 拉到 run 任务、准备执行 Agent
- **THEN** 读取 `agents.model_name` 拿到 `team_models.id`
- **AND** SELECT FROM `team_models` WHERE `id = ?` AND `enabled = TRUE`
- **AND** 解密 `api_key_encrypted`，使用 `model_name`、`api_base_url`、默认参数初始化对应 Provider

#### Scenario: 模型被禁用后的 Agent 行为

- **WHEN** Agent A 引用的模型 `tm_xxx` 被 Team Admin 设置 `enabled=FALSE`
- **AND** A 收到新 run
- **THEN** Worker 在加载模型阶段失败
- **AND** 该 run `status='failed'`，`error_message="model disabled"`
- **AND** A 的 status 不自动变化，仍是 `published`，等待 Team Admin 介入

---

### Requirement: LLMProvider 接口

系统 SHALL 定义 `LLMProvider` 接口，各 Provider 实现（Anthropic、OpenAI、Qwen 等）同时实现 eino 的 `model.BaseChatModel` 接口，以便直接传入 `adk.ChatModelAgentConfig.Model`。

```go
package model

type LLMProvider interface {
    Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
    ChatStream(ctx context.Context, req *ChatRequest) (<-chan *TokenEvent, error)
}

type ChatRequest struct {
    Model       string
    Messages    []Message
    MaxTokens   int
    Temperature float64
    TopP        float64
    Tools       []ToolDef
}

type TokenEvent struct {
    Token string
    Done  bool
    Usage *TokenUsage
}

type TokenUsage struct {
    InputTokens  int
    OutputTokens int
}
```

#### Scenario: 同时实现 eino 接口

- **WHEN** 任何具体 Provider 实现（如 `AnthropicProvider`）被注册
- **THEN** 该实现 SHALL 同时实现 `LLMProvider` 和 `model.BaseChatModel` 两个接口
- **AND** 可直接作为 `adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Model: provider, ...})` 的 Model 参数

#### Scenario: Provider 工厂注册

- **GIVEN** v0.1 至少支持 `anthropic`、`openai`、`qwen` 三个 Provider
- **THEN** 系统 SHALL 在启动时通过 `model.RegisterProvider(name, factory)` 注册各 Provider 工厂
- **AND** 加载模型配置时按 `provider` 字段查询工厂、调用 `factory(apiKey, baseURL, opts)` 实例化

---

### Requirement: 模型管理 API

系统 SHALL 提供以下 API，权限为 Team Admin 以上。

#### Scenario: 列出 Team 模型池

- **WHEN** Team Member 以上调用 `GET /api/teams/{tid}/models`
- **THEN** 返回数组，每项含 `id`、`name`、`provider`、`model_name`、`enabled`、`default_*`、`api_key_preview`
- **AND** 不返回 `api_key_encrypted` 字段

#### Scenario: 添加模型

- **WHEN** Team Admin 或 Owner POST `/api/teams/{tid}/models`，body 形如：
```json
{
  "name": "Claude Sonnet 4.6",
  "provider": "anthropic",
  "model_name": "claude-sonnet-4-6",
  "api_key": "sk-ant-xxx",
  "api_base_url": null,
  "default_max_tokens": 8192,
  "default_temperature": 0.7,
  "rate_limit_per_min": 60,
  "max_tokens_per_day": 5000000
}
```
- **THEN** Gateway 加密 `api_key`，插入 `team_models` 行，返回 201
- **AND** 响应 body 不含 `api_key_encrypted` 明文

#### Scenario: 更新模型

- **WHEN** Team Admin PATCH `/api/teams/{tid}/models/{id}`
- **THEN** 允许更新 `name`、`default_*`、`rate_limit_per_min`、`max_tokens_per_day`、`enabled`
- **AND** 如 body 含 `api_key` 则重新加密替换 `api_key_encrypted`
- **AND** 不允许更新 `provider`（删后新建）

#### Scenario: 删除模型

- **WHEN** Team Admin DELETE `/api/teams/{tid}/models/{id}`
- **AND** 当前有 Agent 引用此模型（`SELECT COUNT(*) FROM agents WHERE model_name=$id` > 0）
- **THEN** 返回 409 Conflict，错误码 `model_in_use`，body 列出引用的 Agent 名称
- **AND** Team Admin 需先迁移 Agent 到其他模型才能删除

#### Scenario: 禁用 vs 删除

- **WHEN** Team Admin 不想物理删除但暂停使用
- **THEN** PATCH `enabled=false`
- **AND** 现存引用 Agent 在下次执行时报 `model disabled` 错误
- **AND** 模型记录仍保留可恢复

---

### Requirement: 平台默认模型回退

系统 SHALL 在 Agent 配置未指定 `model_name` 时回退使用 Team 默认模型或平台默认模型。

#### Scenario: 全平台默认模型

- **WHEN** 系统初始化时读取 `company_config.default_model`
- **THEN** 该值格式为 `{"team_models_id": "tm_xxx"}` 或 null
- **AND** 仅平台 Admin 可改

#### Scenario: Agent 未指定模型时回退

- **WHEN** Agent `model_name` 为空 / NULL
- **THEN** Worker 按以下顺序查找：
  1. Agent 所属 Team 中标记 `is_default=TRUE` 的模型（v0.2 扩展，v0.1 跳过此步）
  2. `company_config.default_model` 指向的模型
- **AND** 都找不到时 run 失败，`error_message="no model available"`

---

### Requirement: 模型管理审计日志

系统 SHALL 对模型增删改操作写审计日志，便于追溯泄密风险。

#### Scenario: 审计字段

- **WHEN** 任何对 `team_models` 表的 INSERT/UPDATE/DELETE 操作
- **THEN** 在 `slog` 中写一条 INFO 日志，包含：
  - `event="model_changed"`
  - `team_id`
  - `model_id`
  - `action`（add/update/delete/enable/disable）
  - `user_id`（操作人）
  - `fields_changed`（数组，不含 api_key 字段名以避免暗示密钥被改）
- **AND** 不写任何 API Key 片段或长度信息

---

### Requirement: 安全约束

- API Key 加密密钥 SHALL 通过 K8s Secret 或外部 Vault 注入，不嵌入镜像或代码
- 模型管理端点 SHALL 校验 `Team Admin` 或更高角色
- Agent 配置 SHALL NOT 包含任何明文或密文 API Key
- 日志、metric label、错误信息 SHALL NOT 包含 API Key

#### Scenario: 权限校验

- **WHEN** Team Member（非 Admin/Owner）尝试 POST/PATCH/DELETE 模型管理端点
- **THEN** RBAC 中间件返回 403 Forbidden

#### Scenario: 越权防护

- **WHEN** 用户 U 是 Team T1 的 Owner，尝试操作 Team T2 的模型
- **THEN** RBAC 中间件查 `team_members(T2, U)` 不命中，返回 403
