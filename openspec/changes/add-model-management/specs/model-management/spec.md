# Spec Delta: model-management

## ADDED Requirements

### Requirement: 加密密钥加载与启动校验

系统 SHALL 在 Gateway 与 Worker 启动早期加载 `MODEL_ENCRYPTION_KEY`（32 字节，base64 或 hex 编码），校验失败时进程退出码 2 且不开放任何端口。

#### Scenario: 密钥合法加载

- **WHEN** 进程启动且 env `MODEL_ENCRYPTION_KEY` 为合法 base64 编码的 32 字节
- **THEN** `LoadEncryptionKey()` 返回 `[]byte` 成功
- **AND** 后续 Encrypt / Decrypt 调用复用此密钥

#### Scenario: 密钥缺失

- **WHEN** 进程启动且 env `MODEL_ENCRYPTION_KEY` 为空字符串
- **THEN** `slog.Error("MODEL_ENCRYPTION_KEY not configured")`
- **AND** `os.Exit(2)`
- **AND** 不开放任何 HTTP 端口

#### Scenario: 密钥长度不足

- **WHEN** 解码后长度 ≠ 32 字节
- **THEN** `slog.Error("MODEL_ENCRYPTION_KEY must be 32 bytes")` + `os.Exit(2)`

### Requirement: LLMProvider 注册框架

系统 SHALL 在 `internal/model` 包提供 Provider 注册框架，支持按 `provider` 字符串查找工厂、实例化 Provider。

#### Scenario: 注册 Provider

- **WHEN** `model.RegisterProvider("anthropic", AnthropicFactory)` 调用
- **THEN** 框架记录 `name → factory` 映射
- **AND** 同一 name 重复注册时 panic（编译期可发现）

#### Scenario: 取 Provider 工厂

- **WHEN** `model.GetProvider("openai")` 调用
- **AND** 已注册
- **THEN** 返回工厂函数
- **AND** 未注册返回 `(nil, false)`

#### Scenario: 启动期一次性注册所有内置 Provider

- **WHEN** Gateway 或 Worker main 启动早期调用 `model.RegisterAllBuiltinProviders()`
- **THEN** 至少注册 `anthropic`、`openai`、`qwen` 三个 Provider
- **AND** 后续 `LoadModel` 调用可命中

### Requirement: Provider 同时实现 eino BaseChatModel

系统 SHALL 让每个 Provider 实现同时满足 `LLMProvider` 与 `eino/components/model.BaseChatModel` 接口，可直接传入 `adk.ChatModelAgentConfig.Model`。

#### Scenario: Anthropic Provider 双接口

- **GIVEN** `AnthropicProvider` 实例
- **THEN** SHALL 同时实现：
  - `Generate(ctx, []Message, ...Option) (*Message, error)`（来自 eino）
  - `Stream(ctx, []Message, ...Option) (StreamReader, error)`（来自 eino）
  - `Chat(ctx, *ChatRequest) (*ChatResponse, error)`（agentmesh 接口）
  - `ChatStream(ctx, *ChatRequest) (<-chan *TokenEvent, error)`（agentmesh 接口）

#### Scenario: 直接用作 ChatModelAgent.Model

- **WHEN** Worker 构建 eino `adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Model: provider, ...})`
- **THEN** 传入的 provider 满足 `BaseChatModel` 接口，编译通过

### Requirement: API Key 加密 / 解密

系统 SHALL 通过 `EncryptAPIKey` / `DecryptAPIKey` 函数封装 AES-256-GCM 加解密，明文密钥仅在内存中短暂存在。

#### Scenario: 写入加密

- **WHEN** Team Admin POST `/api/teams/{tid}/models` 提交含 `api_key="sk-ant-xxx"` 的 body
- **THEN** Gateway 调用 `EncryptAPIKey("sk-ant-xxx")` 得到 base64 密文
- **AND** 将密文写入 `team_models.api_key_encrypted`
- **AND** 函数返回后明文不再被引用（局部变量超出作用域）

#### Scenario: 读取解密

- **WHEN** Worker 调用 `LoadModel(ctx, tm_xxx)` 时
- **THEN** 读取 `api_key_encrypted` 后调用 `DecryptAPIKey()` 得到明文
- **AND** 明文传给 Provider factory 构建 client
- **AND** Provider 实例化完成后函数返回，明文随之释放

#### Scenario: 加解密失败处理

- **WHEN** `DecryptAPIKey()` 因密文损坏返回 error
- **THEN** Worker 标记该 run `failed`，`error_message="model_decryption_failed"`
- **AND** 不暴露具体错误细节给外部 API 调用方

### Requirement: api_key_preview 脱敏展示

系统 SHALL 在任何模型相关 API 响应中以 `api_key_preview` 字段呈现密钥摘要，前 3 字符 + 中间省略号 + 后 4 字符。

#### Scenario: 列表脱敏

- **WHEN** GET `/api/teams/{tid}/models`
- **THEN** 响应每项含 `api_key_preview` 字段，如 `"sk-…ABCD"`
- **AND** SHALL NOT 包含 `api_key`、`api_key_encrypted` 字段

#### Scenario: 详情脱敏

- **WHEN** GET `/api/teams/{tid}/models/{id}`
- **THEN** 同上，仅含 preview

#### Scenario: 写入响应脱敏

- **WHEN** POST 或 PATCH 成功
- **THEN** 响应体不返回完整 `api_key` 明文
- **AND** 仅返回 `id` + `api_key_preview` 或脱敏后的完整对象

#### Scenario: 极短密钥处理

- **WHEN** 密钥长度 ≤ 7 字符
- **THEN** `api_key_preview` 全为 `*` 与字符同长度，避免泄露任何明文片段

### Requirement: Team 模型 CRUD Handler

系统 SHALL 提供 Team 模型 CRUD HTTP handler，权限按 `team-rbac` 矩阵校验，写操作产生审计日志。

#### Scenario: 创建模型权限

- **WHEN** 用户 POST `/api/teams/{tid}/models`
- **AND** 用户在该 Team 角色为 `member`
- **THEN** RBAC 中间件 `RequireTeamRole("owner","admin")` 返回 403

#### Scenario: 创建模型成功

- **WHEN** Team Admin POST `/api/teams/{tid}/models` 提交合法 body
- **THEN** Gateway 校验 `provider` 在已注册工厂列表，否则 400 `invalid_provider`
- **AND** 校验 `model_name`、`api_key` 非空，否则 400 `invalid_request`
- **AND** 调用 `EncryptAPIKey` 加密后 INSERT
- **AND** 写 `slog.Info("model_changed", "action", "add", "team_id", ..., "model_id", ..., "operator", ..., "fields_changed", []string{...})`
- **AND** 审计日志的 `fields_changed` SHALL NOT 出现 `api_key` 或 `api_key_encrypted` 字段名（避免暗示密钥）

#### Scenario: 修改模型 provider 字段被拒

- **WHEN** PATCH 请求 body 含 `provider` 字段
- **THEN** 返回 400，错误码 `provider_immutable`
- **AND** 不进行任何 DB 写入

#### Scenario: 修改模型 api_key

- **WHEN** PATCH body 含 `api_key`
- **THEN** 重新加密并替换 `api_key_encrypted`
- **AND** 审计日志含 `action=rotate_key`（不暴露字段名 `api_key`）

#### Scenario: 删除前引用检查

- **WHEN** DELETE `/api/teams/{tid}/models/{id}`
- **AND** `CountAgentsUsingModel(id) > 0`
- **THEN** 返回 409 `model_in_use`
- **AND** 响应 body 含 `agents: [{agent_id, name}, ...]`（最多 20 条）
- **AND** 不删除模型行

### Requirement: LoadModel 加载函数

系统 SHALL 在 Worker 提供 `LoadModel(ctx, store, teamModelID) (LLMProvider, error)`，封装查表、解密、工厂调用全流程，并缓存 Provider 实例。

#### Scenario: 加载成功

- **WHEN** Worker 调用 `LoadModel(ctx, store, "tm_abc")`
- **AND** 模型 enabled=TRUE
- **AND** Provider 已注册
- **THEN** 返回 `LLMProvider` 实例，error=nil

#### Scenario: 模型不存在或禁用

- **WHEN** `team_models.id` 不存在 或 `enabled=FALSE`
- **THEN** 返回 `(nil, ErrModelNotFound)` 或 `ErrModelDisabled`
- **AND** Worker 调用方将 run 标记 failed，`error_message="model disabled"`

#### Scenario: Provider 未注册

- **WHEN** `team_models.provider = "unknown_provider"`
- **THEN** 返回 `(nil, ErrProviderNotRegistered)`
- **AND** Worker 标记 run failed，`error_message="provider not registered"`

#### Scenario: LRU 缓存命中

- **WHEN** 60 秒内对同一 `team_model_id` 重复 `LoadModel`
- **THEN** 第二次起从内存返回 Provider 实例
- **AND** 不查 DB / 不重新解密 / 不重建 HTTP client

#### Scenario: 缓存手动失效

- **GIVEN** 业务模块（Team 模型 PATCH handler）持有 loader 引用
- **THEN** 模型更新后 SHALL 调用 `loader.Invalidate(team_model_id)`
- **AND** 下一次 LoadModel 重新查 DB 并重建 Provider

### Requirement: 三个内置 Provider 实现

系统 SHALL 在 v0.1 内置 `anthropic`、`openai`、`qwen` 三个 Provider，复用 eino 已有适配，不引入私有 SDK。

#### Scenario: Anthropic Provider

- **GIVEN** 注册名 `anthropic`
- **THEN** 使用 eino 的 Anthropic 适配
- **AND** 支持自定义 `BaseURL`（默认 `https://api.anthropic.com`）
- **AND** 支持 thinking 模式（eino 已支持 Claude `thinking` 参数）

#### Scenario: OpenAI Provider

- **GIVEN** 注册名 `openai`
- **THEN** 使用 eino 的 OpenAI 适配
- **AND** 支持自定义 `BaseURL`（兼容 Azure OpenAI / 代理）

#### Scenario: Qwen Provider

- **GIVEN** 注册名 `qwen`
- **THEN** 内部复用 OpenAI Provider 实现
- **AND** 默认 `BaseURL = https://dashscope.aliyuncs.com/compatible-mode/v1`
- **AND** 调用通义千问 OpenAI 兼容端点

### Requirement: 审计日志合规

系统 SHALL 在所有模型增删改操作后写一条结构化审计日志，禁止任何 API Key 内容（包括长度、片段）出现在日志中。

#### Scenario: 审计字段

- **WHEN** 任何对 `team_models` 表的 INSERT/UPDATE/DELETE 成功完成
- **THEN** 系统写一条 `slog.Info("model_changed", ...)` 日志，含：
  - `team_id`
  - `model_id`
  - `action` ∈ {add, update, rotate_key, enable, disable, delete}
  - `operator_user_id`
  - `fields_changed` 数组（含改动字段名，但 SHALL NOT 含 `api_key` / `api_key_encrypted`）
- **AND** SHALL NOT 含密钥任何片段、长度

#### Scenario: 审计字段在 metric label 中

- **WHEN** Prometheus / metric 系统记录 model_changed 事件
- **THEN** label 仅含 `team_id`、`action`、`provider`
- **AND** 不含 `model_id`（高基数）和 `operator_user_id`（避免高基数 + 用户 ID 暴露）

### Requirement: 错误码定义

系统 SHALL 在模型管理域使用统一错误码，便于前端展示与监控告警分类。

#### Scenario: 错误码表

- **WHEN** API 错误发生
- **THEN** 错误码 ∈ 下列集合：
  - `invalid_provider` (400)
  - `provider_immutable` (400)
  - `invalid_request` (400)
  - `model_not_found` (404)
  - `model_in_use` (409)
  - `model_encryption_failed` (500)
  - `model_decryption_failed` (500)
- **AND** 错误响应统一含 `error`、`message`、`trace_id` 三字段
