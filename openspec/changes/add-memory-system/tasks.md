# Tasks

## 1. MemoryMiddleware

- [ ] 1.1 `internal/memory/middleware.go`：
  - 实现 eino callback `OnRunEnd(ctx, runID, output, error)` 或 adk Middleware
  - run 终态 success → 入队
  - run 终态 failed/cancelled → 不入队（不浪费 LLM 提取）
- [ ] 1.2 入队前：
  - 从 eino state 过滤 user + assistant 消息
  - 截断：最多 10 条 + 每条 ≤ 5000 字
  - `SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX 300`（默认）
  - `ZADD memory:queue {now + 30} "{uid}:{agent_id}"`
- [ ] 1.3 沙盒 run 跳过：metadata.sandbox=true 不入队（spec 已要求）
- [ ] 1.4 评估 run 跳过：thread_id 前缀 `eval-` 不入队
- [ ] 1.5 uid 取值：
  - 外部 API：`runs.metadata_json.uid`（由 C 端 user_mappings 提供）
  - 沙盒：跳过（已 1.3）
  - 当 uid 缺失：跳过 + WARN

## 2. Redis Sorted Set 队列

- [ ] 2.1 `internal/memory/queue.go`：
  - `Enqueue(ctx, uid, agentID, debounceSec)`：ZADD
  - `Claim(ctx, batchSize)`：ZRANGEBYSCORE LIMIT + ZREM 原子认领
  - `Size(ctx) → int`：ZCARD
- [ ] 2.2 Claim 原子性：
```lua
-- 用 ZRANGEBYSCORE 拿候选，对每个 member 调 ZREM
-- 多 Pod 并发：ZREM 返回 1 表示抢到，0 表示已被别 Pod 抢
```
- [ ] 2.3 不使用 Lua 脚本（保持简单），靠 ZREM 原子性即可

## 3. 提取 goroutine

- [ ] 3.1 `internal/memory/extractor.go`：
- [ ] 3.2 `RunExtractorLoop(ctx)`：
  - 启动一个 goroutine（多 Worker 副本各启一个，分布式认领）
  - 主循环每 30s ± 10s 调用 Claim 拿 5 个 member
  - 对每个 member 调 ExtractAndStore
- [ ] 3.3 `ExtractAndStore(ctx, uid, agentID)`：
  1. SCAN 拉所有 `memory:ctx:{uid}:{agentID}:*` keys
  2. GET 拿 context（合并最近一次对话）
  3. 上下文为空 → 跳过（spec scenario "上下文丢失跳过"）
  4. 调 LLM 提取（见下）
  5. UPSERT memories
  6. DEL ctx keys
- [ ] 3.4 失败处理：try/catch 内 WARN，不重试不放回

## 4. LLM 提取

- [ ] 4.1 SELECT 最近 50 条已有记忆作为提示
- [ ] 4.2 Prompt：
```
你是一个记忆提取器。基于用户与 Agent 的对话历史，识别需要记忆的内容。

已有记忆：
[id_7] preference: 用户喜欢正式语气 (confidence=0.9)
...

最近对话：
user: ...
assistant: ...

请返回严格 JSON：
{
  "topOfMind": {"summary": "...", "shouldUpdate": true|false},
  "facts": [
    {"content":"...", "category":"preference|knowledge|context|behavior|goal", "confidence":0.0-1.0, "update_existing":"id_X" or null}
  ]
}
```
- [ ] 4.3 调 Provider（Agent 自己的 model 或 platform 默认 model，配置 `memory.extraction_model`）
- [ ] 4.4 JSON 解析失败 → 跳过 + WARN

## 5. UPSERT memories

- [ ] 5.1 `internal/store/pg/queries/memories.sql`：
  - `UpsertContext(uid, agent_id, memory_type, content, source_thread_id)`
    - ON CONFLICT (uid, agent_id, memory_type, content_md5='context') DO UPDATE SET content=EXCLUDED.content
  - `UpsertFact(uid, agent_id, content, content_md5, fact_category, confidence, embedding, source_thread_id)`
    - ON CONFLICT (uid, agent_id, 'fact', content_md5) DO UPDATE SET confidence=GREATEST(EXCLUDED.confidence, agent_memories.confidence), updated_at=NOW()
  - `UpdateFactConfidence(id, new_confidence)`
  - `SelectRecentMemoriesByUserAgent(uid, agent_id, limit) → []row`
  - `DeleteMemoriesByUserAgent(uid, agent_id)`

## 6. 三层去重

- [ ] 6.1 `internal/memory/dedup.go`：
  - 第一层：LLM 主动（在 Prompt 中提示）
  - 第二层：每日 cronjob 调 `DeduplicateByVectorSimilarity(threshold=0.95)`
    - 扫描每 (uid, agent_id) 的 fact，两两 cosine 比较
    - 删除低 confidence 的（保留高 confidence 的）
  - 第三层：UPSERT 时 content_md5 唯一约束自动
- [ ] 6.2 第二层 cronjob 由 Phase 10 接管，本 proposal 提供 helper 函数

## 7. Embedding 客户端

- [ ] 7.1 `internal/memory/embedding.go`：
```go
type Embedder interface {
    Embed(ctx, text string) ([]float32, error)
    BatchEmbed(ctx, texts []string) ([][]float32, error)
}

func NewEmbedder(cfg EmbeddingConfig) Embedder
```
- [ ] 7.2 Provider：
  - `embeddings/openai.go`：OpenAI text-embedding-3-small（1536 维默认）
  - `embeddings/bge_m3.go`：本地 BGE-M3（HTTP API 调用）
- [ ] 7.3 Redis 缓存：
  - key `embed:{content_md5}`
  - value JSON encoded float32[]
  - TTL 7 天

## 8. 检索

- [ ] 8.1 `internal/memory/retriever.go`：
- [ ] 8.2 `Retrieve(ctx, uid, agentID, queryText) (*Memories, error)`：
  - 并行：
    - Context 全量：SELECT WHERE memory_type != 'fact'（最多 6 行）
    - Fact 混合：
      - Embedding query_text
      - 关键词搜索：plainto_tsquery LIMIT 30
      - 向量搜索：embedding <=> q LIMIT 30
      - RRF 融合 (k=60)
      - 按 confidence * recency_weight 加权（recency_weight = 1 / (1 + days_since_access * 0.01)）
      - top-10
  - 返回结构化 Memories
- [ ] 8.3 session 内冻结：retriever 仅在 session 第一个 run 时被 Runner 调用，结果存 thread metadata（v0.1 简化：每个 run 都调，但缓存 5min）

## 9. Runner 集成

- [ ] 9.1 `internal/worker/runner.go` 修改：
  - run 开始：
    - 取 uid（外部 API 来源，沙盒/评估跳过）
    - 调 retriever.Retrieve(uid, agent_id, first_user_message)
    - 把 memories 渲染成系统 Prompt 片段，插入 SOUL 后
  - run 结束：
    - 注册 MemoryMiddleware 的 OnRunEnd

## 10. 管理 API

- [ ] 10.1 `internal/gateway/handler/memory_handler.go`：
- [ ] 10.2 `GET /api/agents/{name}/memories?uid={uid}`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 返回结构化，不含 embedding
- [ ] 10.3 `DELETE /api/agents/{name}/memories?uid={uid}`：
  - 中间件：`RequireAgentRole("admin")`
  - DeleteMemoriesByUserAgent
  - 写审计日志
- [ ] 10.4 `POST /api/agents/{name}/memories/extract?uid={uid}`：
  - 中间件：`RequireAgentRole("admin")`
  - 立即 ZADD score=now 入队
  - 返回 202

## 11. 配置

- [ ] 11.1 `memory:`
```yaml
memory:
  enabled: true
  debounce_seconds: 30
  poll_interval_base: 30.0
  poll_interval_jitter: 10.0
  context_ttl: 300
  max_facts: 100
  injection_enabled: true
  max_injection_tokens: 2000
  extraction_model: "tm_xxx_or_default"   # 优先用 Agent 自带模型，配此 ID 用平台默认
  retrieval:
    backend: "vector"
    top_k: 10
    embedding_model: "text-embedding-3-small"
    embedding_dimensions: 1536
    rrf_k: 60
  fact_retention:
    max_per_user_agent: 100
    days: 90
```

## 12. 启动校验

- [ ] 12.1 校验 context_ttl > debounce_seconds，否则启动失败
- [ ] 12.2 校验 embedding_dimensions 与 schema 中 VECTOR(1536) 一致
- [ ] 12.3 emb 不可用 → WARN（仅影响 fact 提取，context 仍能工作）

## 13. 降级模式

- [ ] 13.1 ZADD 连续失败 N 次 → 切换 local timer 模式（30s 后直接提取）
- [ ] 13.2 ZRANGEBYSCORE 连续失败 → 提取协程 sleep 5 分钟后重试连接

## 14. 指标

- [ ] 14.1 `memory_enqueue_total{agent_id}` (Counter)
- [ ] 14.2 `memory_extract_total{agent_id, status}` (Counter)
- [ ] 14.3 `memory_extract_duration_seconds` (Histogram)
- [ ] 14.4 `memory_queue_size` (Gauge)
- [ ] 14.5 `memory_dedup_layer_hits_total{layer}` (Counter)
- [ ] 14.6 `memory_embedding_calls_total{model}` (Counter)

## 15. 测试

- [ ] 15.1 `middleware_test.go`：success run 入队 / failed 不入队 / sandbox 跳过
- [ ] 15.2 `queue_test.go`：多 Pod 模拟 ZREM 原子认领
- [ ] 15.3 `extractor_test.go`：mock LLM 返回 JSON → UPSERT
- [ ] 15.4 `retriever_test.go`：RRF 融合 + 加权排序
- [ ] 15.5 `embedding_test.go`：缓存命中 / 未命中

## 16. 集成测试

- [ ] 16.1 testcontainers PG + Redis：
  - 完整链路：run 完成 → 30s 后提取 → memories 写入 → 下一个 run 检索

## 17. 文档

- [ ] 17.1 docs/memory-internals.md：架构 + 防抖 + 三层去重
- [ ] 17.2 docs/api/memory.md：管理 API 示例
