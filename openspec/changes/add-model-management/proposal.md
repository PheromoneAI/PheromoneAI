# Change: Team 模型池与 LLMProvider 接口

## Why

`model-management` spec 已定义 `team_models` 表、API Key 加密存储约束、`LLMProvider` 接口、自动回退逻辑等。但目前 schema 已建好（`add-schema-agents` 的 `team_models` 表），还缺：

1. CRUD handler（Team Admin 在前端管理模型池）
2. 加密 / 解密的具体实现（接驳 `add-crypto-and-jwt-utilities` 的 AES-256-GCM 工具）
3. Provider 注册框架 + Anthropic / OpenAI / 阿里通义 三个具体实现（v0.1 必备）
4. Worker 侧的 `LoadModel(ctx, agentID)` 函数（封装查表 + 解密 + 实例化）

这是 Phase 5 Agent 沙盒能跑通的关键依赖：没有 LLMProvider 链路，Agent 无法对话。

## What Changes

- 新增 Team 模型 CRUD handler：`GET/POST/PATCH/DELETE /api/teams/{tid}/models[/{id}]`
- 新增加密助手 `internal/model/encryption.go`（基于 `crypto` capability 的 AES-256-GCM）
- 新增 `LLMProvider` 接口 + `RegisterProvider` 注册框架（`internal/model/provider.go`）
- 实现三个 Provider：
  - `AnthropicProvider`（直接调 `eino/components/model/claude` 包装）
  - `OpenAIProvider`（`eino/components/model/openai`）
  - `QwenProvider`（兼容 OpenAI Chat Completions 协议，`base_url` 指向通义）
- 新增 `internal/model/loader.go` 提供 `LoadModel(ctx, teamModelID) (LLMProvider, error)`
- 新增 `default_max_tokens` / `default_temperature` 默认值校验与回退
- 新增审计日志：增删改写 `slog.Info("model_changed", ...)`
- 列表 / 详情 API 返回 `api_key_preview`（前 3 + 后 4 字符）而非完整密钥
- v0.1 暂不实现"平台默认模型"管理端点（`company_config.default_model` 由 Phase 10 cronjob 或 Admin SQL 操作），但 LoadModel 已支持回退查询

## Impact

- 影响 spec：`model-management` ADDED Requirements（细化加密实现、Provider 工厂、CRUD handler 行为）
- 影响代码：
  - 新建 `internal/model/provider.go`（接口 + 注册框架）
  - 新建 `internal/model/encryption.go`（密钥加载 + AES helper）
  - 新建 `internal/model/loader.go`（按 `team_models.id` 加载 Provider）
  - 新建 `internal/model/providers/anthropic.go`
  - 新建 `internal/model/providers/openai.go`
  - 新建 `internal/model/providers/qwen.go`
  - 新建 `internal/gateway/handler/team_model_handler.go`
  - 新建 `internal/store/pg/queries/team_models.sql`
  - 修改 `cmd/gateway/main.go` / `cmd/worker/main.go`：启动时加载 `MODEL_ENCRYPTION_KEY` + 调用 `model.RegisterAllBuiltinProviders()`
  - 修改 `internal/gateway/server.go` 注册路由

## Dependencies

- `add-schema-agents`（提供 `team_models` 表）
- `add-rbac-middleware`（提供 `RequireTeamRole`）
- `add-crypto-and-jwt-utilities`（提供 AES-256-GCM 工具）
- `bootstrap-config-and-logging`（提供 `MODEL_ENCRYPTION_KEY` env 注入）

## Non-goals

- 不实现"模型市场"（公共模型一键导入）—— v0.2
- 不实现"按 Agent 覆盖模型参数"（已通过 `agents.extra_config` 配置，本 proposal 不处理）
- 不实现平台默认模型的 Web 管理界面（DB 直改或 SQL 脚本）
- 不实现 Provider 健康检查 / 自动切换（v0.2 可加）
- 不实现 BGE-M3 等 Embedding 模型管理（记忆系统 proposal 处理）
- 不实现 Provider 调用计费 / Token 精确核算（rate-limit-quota proposal 处理）
