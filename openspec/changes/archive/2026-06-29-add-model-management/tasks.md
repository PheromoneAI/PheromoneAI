# Tasks

## 1. 加密工具

- [x] 1.1 `internal/model/encryption.go`：
  - `LoadEncryptionKey() ([]byte, error)`：从 env `MODEL_ENCRYPTION_KEY` 读取（base64 或 hex），校验长度 = 32 字节
  - `EncryptAPIKey(plain string) (string, error)`：基于 `crypto.AESGCM` 包装，输出 base64 密文
  - `DecryptAPIKey(cipher string) (string, error)`
- [x] 1.2 启动时校验：
  - 在 `cmd/gateway/main.go` 与 `cmd/worker/main.go` 启动早期调用 `LoadEncryptionKey()`
  - 失败 → `slog.Error("MODEL_ENCRYPTION_KEY not configured")` 后 `os.Exit(2)`
- [x] 1.3 `MaskAPIKey(plain string) string`：返回 `sk-...xxxx` 形式（前 3 + 后 4，中间 `…`），用于响应展示

## 2. LLMProvider 接口

- [x] 2.1 `internal/model/provider.go`：
```go
type LLMProvider interface {
    Chat(ctx, *ChatRequest) (*ChatResponse, error)
    ChatStream(ctx, *ChatRequest) (<-chan *TokenEvent, error)
}
```
- [x] 2.2 同时实现 `eino/components/model.BaseChatModel` 接口（直接 embed 或 adapter）
- [x] 2.3 注册框架：
```go
type ProviderFactory func(cfg ProviderConfig) (LLMProvider, error)
func RegisterProvider(name string, factory ProviderFactory)
func GetProvider(name string) (ProviderFactory, bool)
```
- [x] 2.4 `ProviderConfig` 含 `APIKey`、`BaseURL`、`ModelName`、`DefaultMaxTokens`、`DefaultTemperature`、`DefaultTopP`

## 3. Provider 具体实现

- [x] 3.1 `internal/model/providers/anthropic.go`：
  - 用 `eino/components/model/anthropic`（或 eino 提供的官方 wrapper）
  - 不直接调 SDK，复用 eino 已有适配
  - init() 中调 `model.RegisterProvider("anthropic", ...)`
- [x] 3.2 `internal/model/providers/openai.go`：
  - 用 `eino/components/model/openai`
  - 支持自定义 `BaseURL`（兼容代理 / Azure）
- [x] 3.3 `internal/model/providers/qwen.go`：
  - 复用 OpenAI Chat Completions 协议（通义千问开放 OpenAI 兼容端点）
  - 默认 `BaseURL = https://dashscope.aliyuncs.com/compatible-mode/v1`
- [x] 3.4 `internal/model/builtin.go`：
  - `RegisterAllBuiltinProviders()`：聚合调用三个 Provider 的 init
  - main 中显式调用，避免靠 init 顺序

## 4. Worker 侧 Loader

- [x] 4.1 `internal/model/loader.go`：
```go
func LoadModel(ctx, store, teamModelID) (LLMProvider, error)
```
- [x] 4.2 实现：
  1. SELECT FROM team_models WHERE id=? AND enabled=TRUE
  2. 找不到 → return ErrModelNotFound（含 `pheromoneai.ErrModelDisabled`）
  3. 解密 `api_key_encrypted`
  4. 找 `GetProvider(provider)` 工厂，找不到 → ErrProviderNotRegistered
  5. 调 factory 实例化 Provider
- [x] 4.3 回退逻辑（当 `model_name` 为 nil 时由调用方处理）：
  - `LoadModelForAgent(ctx, store, agentID)`：先按 `agents.model_name`，为 null 时查 `company_config.default_model`
- [x] 4.4 Provider 实例 LRU 缓存（key=team_model_id，size=256，TTL=60s），减少每次 run 解密开销
  - 写入 `team_models` 时通过 Redis Pub/Sub 失效 key（频道 `team_model:{id}:invalidate`），具体频道由 streambridge proposal 接入；本 proposal 先支持手动 `Invalidate(id)`

## 5. sqlc 查询

- [x] 5.1 `internal/store/pg/queries/team_models.sql`：
  - `CreateTeamModel(...)`
  - `GetTeamModelByID(id) → row`
  - `ListTeamModels(team_id) → []row`
  - `UpdateTeamModel(id, name, api_base_url, api_key_encrypted?, default_*, rate_limit_per_min, max_tokens_per_day, enabled, updated_at)`
  - `DeleteTeamModel(id)`
  - `CountAgentsUsingModel(model_id) → int`（删除前校验）

## 6. CRUD Handler

- [x] 6.1 `GET /api/teams/{tid}/models`：
  - 中间件：`RequireTeamRole("owner","admin","member")`
  - 返回数组，每项含 `api_key_preview` 而非密文
- [x] 6.2 `POST /api/teams/{tid}/models`：
  - 中间件：`RequireTeamRole("owner","admin")`
  - 校验 `provider` ∈ {anthropic, openai, qwen, ...已注册}
  - 校验 `model_name`、`api_key` 非空
  - 加密 `api_key` → INSERT
  - 写审计日志 `model_changed action=add`
- [x] 6.3 `PATCH /api/teams/{tid}/models/{id}`：
  - 允许改 `name`、`default_*`、`rate_limit_per_min`、`max_tokens_per_day`、`enabled`
  - body 含 `api_key` 时重新加密替换
  - 不允许改 `provider`（返回 400 `provider_immutable`）
  - 写审计日志（不暴露具体字段值，仅 `fields_changed` 列表，不含 api_key）
- [x] 6.4 `DELETE /api/teams/{tid}/models/{id}`：
  - 调用 `CountAgentsUsingModel(id)`：> 0 → 409 `model_in_use`，body 列出引用 Agent 名称（前 20 条）
  - 物理删除（无软删，因为 Team 内可读名字立即让用户区分新增 / 删除）
  - 写审计日志

## 7. 列表 / 详情响应脱敏

- [x] 7.1 任何模型相关响应（GET list / GET one / POST 返回体 / PATCH 返回体）SHALL NOT 包含：
  - 完整 `api_key` 明文
  - `api_key_encrypted` 字段（不要返回给前端）
- [x] 7.2 SHALL 包含 `api_key_preview`：`MaskAPIKey(decrypted)` 计算后返回
- [x] 7.3 POST 返回体可以仅返回 `id` + `api_key_preview`，不强制返回完整对象

## 8. 错误码

- [x] 8.1 错误码：
  - `invalid_provider` (400)
  - `provider_immutable` (400)
  - `model_not_found` (404)
  - `model_in_use` (409)
  - `model_encryption_failed` (500，含 trace_id)
  - `model_decryption_failed` (500)

## 9. 测试

- [x] 9.1 `encryption_test.go`：加密 → 解密 → 明文一致
- [x] 9.2 `provider_test.go`：注册 → 取出 → 工厂调用正常
- [x] 9.3 `loader_test.go`（mock store）：
  - 找不到 → ErrModelNotFound
  - enabled=false → ErrModelNotFound（视为不可用）
  - Provider 未注册 → ErrProviderNotRegistered
- [x] 9.4 `team_model_handler_test.go`：
  - 创建模型 → 列表返回 api_key_preview，不返回明文
  - 修改模型 api_key → 解密后能拿到新明文
  - 删除有引用模型 409
  - 非 Admin 创建模型 403

## 10. 集成测试

- [x] 10.1 testcontainers PG + 真实 AES：
  - 完整 CRUD 流程
  - 加密密钥旋转后旧数据解密失败（验证）
- [x] 10.2 mock 一个 Provider 工厂，验证 LoadModel 命中

## 11. 文档

- [x] 11.1 docs/operations.md：`MODEL_ENCRYPTION_KEY` 配置说明（base64 32字节生成方式）
- [x] 11.2 docs/operations.md：Provider 列表与已支持模型
- [x] 11.3 README 模型管理 API 示例
