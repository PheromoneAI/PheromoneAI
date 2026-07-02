# Design Decisions

## Provider 接口与 eino 集成

eino 已有 `model.BaseChatModel` 接口，pheromoneai 不复刻、而是让 Provider **同时** 实现 `model.BaseChatModel` 与 pheromoneai 自己的 `LLMProvider`，原因：

| 用途 | 接口 |
|------|------|
| eino runner 直接调用 | `model.BaseChatModel`（Generate / Stream） |
| 平台自有功能（健康检查、计费、log/metric 包装） | `LLMProvider`（语义更贴 pheromoneai） |

具体实现：Provider 结构 embed `eino/components/model` 的已有实现（如 `openai.ChatModel`），通过 method forward 满足 `LLMProvider` 接口。

避免：fork eino 重写 / 自己写 HTTP 调用。

## Provider 工厂注册策略

| 方案 | 取舍 |
|------|------|
| `init()` 自注册（导入 `_ "providers/anthropic"`） | 不显式可见，编译期错过 |
| 显式 `RegisterAllBuiltinProviders()` 在 main 调用 | 可控，方便 binary 按需裁剪 |

**采纳**：显式注册。`cmd/gateway/main.go` 与 `cmd/worker/main.go` 启动早期调用 `model.RegisterAllBuiltinProviders()`，让加载顺序清晰。

## 加密密钥管理

| 方案 | 取舍 |
|------|------|
| 单一 MODEL_ENCRYPTION_KEY | 简单，旋转需重写所有密文 |
| KEK + DEK（Envelope Encryption） | 旋转便宜，复杂度高 |
| 外接 KMS（AWS / Vault Transit） | 生产更稳，但本地开发复杂 |

**v0.1 采纳**：单一 `MODEL_ENCRYPTION_KEY`（32 字节，env 注入或 K8s Secret），文档明确"旋转需 SQL 脚本批量解密 + 重新加密"。

未来 v0.2+ 可演进到 Envelope Encryption 或 Vault Transit，接口（`EncryptAPIKey` / `DecryptAPIKey`）保持不变，仅替换实现。

## API Key 暴露面分析

| 出口 | 是否含明文 / 密文 |
|------|-----------------|
| 列表 / 详情 API 响应 | ❌ 仅 `api_key_preview` |
| 日志 (slog) | ❌ 永不写 |
| metric label | ❌ 永不写 |
| trace span | ❌ 永不写 |
| 错误响应 body | ❌ 仅错误码 |
| 内存 | ✅ 短暂存在，函数返回后释放 |
| DB | ✅ 密文（AES-256-GCM） |

`MaskAPIKey` 实现：

```go
func MaskAPIKey(plain string) string {
    n := len(plain)
    if n <= 7 { return strings.Repeat("*", n) }
    return plain[:3] + strings.Repeat("…", 1) + plain[n-4:]
}
```

不暴露长度（仅前 3 后 4），减少破解线索。

## 删除 vs 禁用

| 操作 | 行为 |
|------|------|
| `PATCH enabled=false` | 软停用，已有 Agent 下次执行报错；保留记录可恢复 |
| `DELETE` | 物理删除；前提：无 Agent 引用 |

不实现"模型软删除"：模型记录数量少（一个 Team 通常 < 20 个），物理删除即可，无需 30 天保留。

## CountAgentsUsingModel 防御

删除前的 COUNT 查询：

```sql
SELECT COUNT(*) FROM agents
WHERE model_name = $1 AND deleted_at IS NULL;
```

要点：
- 必须过滤 `deleted_at IS NULL`（软删 Agent 不算引用）
- 不锁表（接受短窗口竞态：删除模型瞬间正好有 Agent 引用——下次执行报错即可）

## Provider 实例缓存

每次 Worker 加载 run 都查 DB 解密 + 调 factory 实例化，对热点 Agent 是浪费。采用 LRU 缓存：

| 维度 | 选择 |
|------|------|
| Key | `team_model_id` |
| Value | `LLMProvider` 实例 |
| 容量 | 256 |
| TTL | 60 秒 |
| 失效触发 | 配置更新（手动 Invalidate）+ TTL 自然过期 |

缓存命中省去 DB 查询 + 解密（~1ms）。

注意：HTTP Client 等共享资源应在工厂内自行管理（Anthropic / OpenAI Provider 在创建时构建 client，缓存命中复用），不被 LRU TTL 触发频繁重建。

## Qwen Provider 实现

通义千问已开放 OpenAI 兼容端点（`dashscope.aliyuncs.com/compatible-mode/v1`），我们不接其私有 SDK，直接复用 `OpenAIProvider` 但默认 BaseURL 不同：

```go
func NewQwenProvider(cfg ProviderConfig) (LLMProvider, error) {
    if cfg.BaseURL == "" {
        cfg.BaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
    }
    return NewOpenAIProvider(cfg)
}
```

好处：少一份代码维护，未来 Qwen 协议增量改进时仍可单独 fork。

## 默认参数回退

| 字段 | 缺省 | 来源 |
|------|------|------|
| `default_max_tokens` | 4096 | 模型表字段 → ProviderConfig |
| `default_temperature` | 0.7 | 同 |
| `default_top_p` | 1.0 | 同 |

调用时优先级：Agent extra_config > team_models.default_* > Provider 内置默认

Provider 内置默认作为最后兜底，避免 Agent 配置缺失时崩溃。

## 不在本 proposal 处理的字段

- `rate_limit_per_min` / `max_tokens_per_day`：仅做存储，配额校验在 `rate-limit-quota` proposal 实现
- `created_by` / `created_at` / `updated_at`：sqlc 自动填，handler 不暴露给用户
- `is_default` 字段：v0.1 spec 提到"Team 默认模型 v0.2 扩展"，本 proposal 不实现

## 与 fallback_model_name 的关系

`agent-platform` spec 提到 Agent 可配置 `fallback_model_name`。本 proposal 仅提供 `team_models` 表 CRUD，不实现 fallback 机制（Worker 在 LoadModel 失败时怎么 fallback 由 Agent CRUD / 执行引擎 proposal 处理）。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| Vault Go client | v0.1 用 env，v0.2 视情况引入 |
| 通义千问 dashscope SDK | OpenAI 兼容协议已够用 |
| Azure OpenAI SDK | OpenAI Provider 通过 BaseURL 已支持 |
| LangChain Go | 我们已选 eino |
