# D4. 模型管理

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 4.1 设计原则

- **模型在 Team 级配置**：Team Admin 配置可用的模型列表（含 API Key、Base URL 等）
- **Agent 只做选择**：创建 Agent 时从 Team 模型池中选一个，不自己配模型
- **密钥不落地 Agent**：API Key 存在 Team 级模型配置中，Agent 配置不包含密钥

## 4.2 数据模型

```sql
-- Team 级模型池
CREATE TABLE team_models (
    id              VARCHAR(64) PRIMARY KEY,          -- 'tm_xxx'
    team_id         VARCHAR(64) NOT NULL REFERENCES teams(team_id) ON DELETE CASCADE,
    name            VARCHAR(128) NOT NULL,             -- "Claude Sonnet 4.6"
    provider        VARCHAR(32) NOT NULL,              -- 'anthropic' / 'openai' / 'local'
    model_name      VARCHAR(128) NOT NULL,             -- 'claude-sonnet-4-6-20250514'
    
    -- 连接配置 (AES-256-GCM 加密)
    api_base_url    VARCHAR(512),                      -- null = provider 默认
    api_key_encrypted VARCHAR(512) NOT NULL,
    
    -- 默认参数 (Agent 可覆盖)
    default_max_tokens INTEGER DEFAULT 4096,
    default_temperature FLOAT DEFAULT 0.7,
    default_top_p    FLOAT DEFAULT 1.0,
    
    -- 配额 (可 null = 不限)
    rate_limit_per_min INTEGER,
    max_tokens_per_day BIGINT,
    
    enabled         BOOLEAN DEFAULT TRUE,
    created_by      VARCHAR(64) NOT NULL,
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_team_models_team ON team_models (team_id);
```

> **字段语义说明**：`agents.model_name` 字段存储的是 `team_models.id`（外键值，如 `tm_abc123`），**不是**模型名字符串（如 `claude-sonnet-4-6`）。模型名字符串存在 `team_models.model_name` 中。Worker 执行时先用 `agents.model_name` 查到 `team_models` 记录，再获取 `api_key_encrypted` 和 `model_name`。

## 4.3 Provider 接口

以下 `LLMProvider` 是 pheromoneai 自定义的 Provider 包装接口，各实现（Anthropic、OpenAI 等）同时也实现 eino 的 `model.BaseChatModel` 接口，以便直接传入 `adk.ChatModelAgentConfig.Model`。

```go
// internal/model/provider.go

type LLMProvider interface {
    // 同步对话
    Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
    // 流式对话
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
    Token   string
    Done    bool
    Usage   *TokenUsage
}

type TokenUsage struct {
    InputTokens  int
    OutputTokens int
}
```

## 4.4 模型注册与使用流程

```
1. Team Admin 在 Team 设置页添加模型:
   - 选 Provider (Anthropic / OpenAI / 本地)
   - 填 API Key (加密存储)
   - 设置默认参数和配额

2. 创建 Agent 时:
   - 下拉框展示 Team 下所有 enabled 的模型
   - Agent 创建者选一个
   - Agent 配置存 model_name = team_models.id

3. Worker 执行 Agent 时:
   - 从 agents 表拿到 model_name
   - 查 team_models 表获取 api_key、base_url
   - 初始化对应的 LLMProvider
   - 调用 ChatStream
```

## 4.5 Provider 实现

```go
// internal/model/providers/anthropic.go
type AnthropicProvider struct {
    apiKey  string
    baseURL string
    client  *http.Client
}

func NewAnthropicProvider(apiKey, baseURL string) *AnthropicProvider {
    return &AnthropicProvider{
        apiKey:  apiKey,
        baseURL: baseURL,
        client:  &http.Client{Timeout: 5 * time.Minute},
    }
}

func (p *AnthropicProvider) ChatStream(ctx context.Context, req *ChatRequest) (<-chan *TokenEvent, error) {
    // 调用 Anthropic Messages API (streaming)
    // 返回 token channel
}

// internal/model/providers/openai.go
type OpenAIProvider struct {
    apiKey  string
    baseURL string
    client  *http.Client
}
// ... 类似实现
```

## 4.6 安全

| 措施 | 说明 |
|------|------|
| API Key 加密存储 | AES-256-GCM，密钥来自 K8s Secret |
| 日志脱敏 | API Key 不出现在任何日志中 |
| RBAC 控制 | 只有 Team Admin 以上可以增删改模型配置 |
| Agent 隔离 | Agent 配置中不存 API Key，只存 model ID 引用 |

## 4.7 将来扩展

- **模型优先级/回退**：Agent 可配置主模型 + 回退模型
- **Token 计费**：按 Team 统计各模型的 token 消耗
- **本地模型**：支持 Ollama/vLLM 等自部署模型
- **速率限制**：按模型 + Team 配置 RPM/TPM 上限
