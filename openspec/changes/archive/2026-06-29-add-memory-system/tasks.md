# Tasks

## 1. MemoryMiddleware

- [x] 1.1 `internal/memory/middleware.go`：
  - 实现 eino callback `OnRunEnd(ctx, runID, output, error)` 或 adk Middleware
  - run 终态 success → 入队
  - run 终态 failed/cancelled → 不入队（不浪费 LLM 提取）
- [x] 1.2 入队前：
  - 从 eino state 过滤 user + assistant 消息
  - 截断：最多 10 条 + 每条 ≤ 5000 字
  - `SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX 300`（默认）
  - `ZADD memory:queue {now + 30} "{uid}:{agent_id}"`
- [x] 1.3 沙盒 run 跳过：metadata.sandbox=true 不入队（spec 已要求）
- [x] 1.4 评估 run 跳过：thread_id 前缀 `eval-` 不入队
- [x] 1.5 uid 取值：
  - 外部 API：`runs.metadata_json.uid`（由 C 端 user_mappings 提供）
  - 沙盒：跳过（已 1.3）
  - 当 uid 缺失：跳过 + WARN

## 2. Redis Sorted Set 队列

- [x] 2.1 `internal/memory/queue.go`：
  - `Enqueue(ctx, uid, agentID, debounceSec)`：ZADD
  - `Claim(ctx, batchSize)`：ZRANGEBYSCORE LIMIT + ZREM 原子认领
  - `Size(ctx) → int`：ZCARD
- [x] 2.2 Claim 原子性：
```lua
-- 用 ZRANGEBYSCORE 拿候选，对每个 member 调 ZREM
-- 多 Pod 并发：ZREM 返回 1 表示抢到，0 表示已被别 Pod 抢
```
- [x] 2.3 不使用 Lua 脚本（保持简单），靠 ZREM 原子性即可

## 3. 提取 goroutine

- [x] 3.1 `internal/memory/extractor.go`：
- [x] 3.2 `RunExtractorLoop(ctx)`：
  - 启动一个 goroutine（多 Worker 副本各启一个，分布式认领）
  - 主循环每 30s ± 10s 调用 Claim 拿 5 个 member
  - 对每个 member 调 ExtractAndStore
- [x] 3.3 `ExtractAndStore(ctx, uid, agentID)`：
  1. SCAN 拉所有 `memory:ctx:{uid}:{agentID}:*` keys
  2. GET 拿 context（合并最近一次对话）
  3. 上下文为空 → 跳过（spec scenario "上下文丢失跳过"）
  4. 调 LLM 提取（见下）
  5. UPSERT memories
  6. DEL ctx keys
- [x] 3.4 失败处理：try/catch 内 WARN，不重试不放回

## 4. LLM 提取

- [x] 4.1 SELECT 最近 50 条已有记忆作为提示
- [x] 4.2 Prompt：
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
- [x] 4.3 调 Provider（Agent 自己的 model 或 platform 默认 model，配置 `memory.extraction_model`）
- [x] 4.4 JSON 解析失败 → 跳过 + WARN

## 5. UPSERT memories

- [x] 5.1 `internal/store/pg/queries/memories.sql`：
  - `UpsertContext(uid, agent_id, memory_type, content, source_thread_id)`
    - ON CONFLICT (uid, agent_id, memory_type, content_md5='context') DO UPDATE SET content=EXCLUDED.content
  - `UpsertFact(uid, agent_id, content, content_md5, fact_category, confidence, embedding, source_thread_id)`
    - ON CONFLICT (uid, agent_id, 'fact', content_md5) DO UPDATE SET confidence=GREATEST(EXCLUDED.confidence, agent_memories.confidence), updated_at=NOW()
  - `UpdateFactConfidence(id, new_confidence)`
  - `SelectRecentMemoriesByUserAgent(uid, agent_id, limit) → []row`
  - `DeleteMemoriesByUserAgent(uid, agent_id)`

## 6. 三层去重

- [x] 6.1 `internal/memory/dedup.go`：
  - 第一层：LLM 主动（在 Prompt 中提示）
  - 第二层：每日 cronjob 调 `DeduplicateByVectorSimilarity(threshold=0.95)`
    - 扫描每 (uid, agent_id) 的 fact，两两 cosine 比较
    - 删除低 confidence 的（保留高 confidence 的）
  - 第三层：UPSERT 时 content_md5 唯一约束自动
- [x] 6.2 第二层 cronjob 由 Phase 10 接管，本 proposal 提供 helper 函数

## 7. Embedding 客户端

- [x] 7.1 `internal/memory/embedding.go`：
```go
type Embedder interface {
    Embed(ctx, text string) ([]float32, error)
    BatchEmbed(ctx, texts []string) ([][]float32, error)
}

func NewEmbedder(cfg EmbeddingConfig) Embedder
```
- [x] 7.2 Provider：
  - `embeddings/openai.go`：OpenAI text-embedding-3-small（1536 维默认）
  - `embeddings/bge_m3.go`：本地 BGE-M3（HTTP API 调用）
- [x] 7.3 Redis 缓存：
  - key `embed:{content_md5}`
  - value JSON encoded float32[]
  - TTL 7 天

## 8. 检索

- [x] 8.1 `internal/memory/retriever.go`：
- [x] 8.2 `Retrieve(ctx, uid, agentID, queryText) (*Memories, error)`：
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
- [x] 8.3 session 内冻结：retriever 仅在 session 第一个 run 时被 Runner 调用，结果存 thread metadata（v0.1 简化：每个 run 都调，但缓存 5min）

## 9. Runner 集成

- [x] 9.1 `internal/worker/runner.go` 修改：
  - run 开始：
    - 取 uid（外部 API 来源，沙盒/评估跳过）
    - 调 retriever.Retrieve(uid, agent_id, first_user_message)
    - 把 memories 渲染成系统 Prompt 片段，插入 SOUL 后
  - run 结束：
    - 注册 MemoryMiddleware 的 OnRunEnd

## 10. 管理 API

- [x] 10.1 `internal/gateway/handler/memory_handler.go`：
- [x] 10.2 `GET /api/agents/{name}/memories?uid={uid}`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 返回结构化，不含 embedding
- [x] 10.3 `DELETE /api/agents/{name}/memories?uid={uid}`：
  - 中间件：`RequireAgentRole("admin")`
  - DeleteMemoriesByUserAgent
  - 写审计日志
- [x] 10.4 `POST /api/agents/{name}/memories/extract?uid={uid}`：
  - 中间件：`RequireAgentRole("admin")`
  - 立即 ZADD score=now 入队
  - 返回 202

## 11. 配置

- [x] 11.1 `memory:`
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

- [x] 12.1 校验 context_ttl > debounce_seconds，否则启动失败
- [x] 12.2 校验 embedding_dimensions 与 schema 中 VECTOR(1536) 一致
- [x] 12.3 emb 不可用 → WARN（仅影响 fact 提取，context 仍能工作）

## 13. 降级模式

- [ ] 13.1 ❌ deferred to v0.2: ZADD 连续失败 N 次 → 切换 local timer 模式。UNIQUE 约束 + 下次用户消息重新入队已保证数据正确性；Redis 宕机是更广泛的平台问题（streambridge cancel 通道也会死）。v0.1 ZADD 失败仅 WARN + `memory_enqueue_total{status="error"}` + 丢弃。
- [ ] 13.2 ❌ deferred to v0.2: ZRANGEBYSCORE 连续失败 → 提取协程 sleep 5 分钟后重试连接。同上理由，降级路径半测试成本高、收益低。

## 14. 指标

- [x] 14.1 `memory_enqueue_total{agent_id}` (Counter)
- [x] 14.2 `memory_extract_total{agent_id, status}` (Counter)
- [x] 14.3 `memory_extract_duration_seconds` (Histogram)
- [x] 14.4 `memory_queue_size` (Gauge)
- [x] 14.5 `memory_dedup_layer_hits_total{layer}` (Counter)
- [x] 14.6 `memory_embedding_calls_total{model}` (Counter)

## 15. 测试

- [x] 15.1 `middleware_test.go`：success run 入队 / failed 不入队 / sandbox 跳过
- [x] 15.2 `queue_test.go`：多 Pod 模拟 ZREM 原子认领
- [x] 15.3 `extractor_test.go`：mock LLM 返回 JSON → UPSERT
- [x] 15.4 `retriever_test.go`：RRF 融合 + 加权排序
- [x] 15.5 `embedding_test.go`：缓存命中 / 未命中

## 16. 集成测试

- [x] 16.1 testcontainers PG + Redis：
  - 完整链路：run 完成 → 30s 后提取 → memories 写入 → 下一个 run 检索

## 17. 文档

- [x] 17.1 docs/memory-internals.md：架构 + 防抖 + 三层去重
- [x] 17.2 docs/api/memory.md：管理 API 示例

---

## 落地总结（add-memory-system，Phase 8，2026-06-30）

实现完整跨会话记忆链路：MemoryMiddleware（pheromoneai-owned hook，非 eino callback）→ Redis Sorted Set 防抖队列 → ExtractorLoop LLM 提取 → pgvector 混合检索 → SOUL 注入。`internal/memory` 包（store/queue/middleware/extractor/retriever/dedup/embedding/metrics + embeddings 子包 + handler 子包）+ `internal/store/pg/memory_store.go` + `memories.sql`（8 查询）+ `internal/worker/runner.go` 集成 + cmd/worker + cmd/admin 装配。

### 落点偏差（以现有代码为准，spec/tasks 笔误）

1. **task 1.1**：MemoryMiddleware 不是 eino callback.Handler（eino v0.9.1 的 adk.Runner.Run 返回 AsyncIterator 无 callback 注入点），是 pheromoneai-owned hook，由 `runner.finishRun`→`enqueueMemory` 在 success 时调用（同 SetCallbackConfig hook 模式）。
2. **task 10.1**：handler 落 `internal/memory/handler`（非 `internal/gateway/handler`，该目录不存在）。管理 API 挂 admin JWT 组（ARCHITECTURE §2 admin 表）。
3. **task 1.4 / spec eval-skip**：用 `thread_id` 前缀 `eval-`（spec 原文），非 metadata.eval=true。跨 worktree 契约：eval-system 需给 thread_id 加 eval- 前缀。
4. **task 9.1**：retriever 注入点 = Execute step 4（LoadCapabilities）后、step 5（buildAgent）前。
5. **task 7.2**：OpenAI/BGE-M3 embedder 直连 OpenAI 兼容 `/v1/embeddings` HTTP（不依赖 eino-ext EmbeddingClient 的 callback ctx），float64→float32 转换。
6. **task 13.1/13.2**：❌ deferred to v0.2（降级 local-timer）。
7. **task 14.1/14.2**：指标去掉 `agent_id` 高基数标签（跟随 `worker.Metrics` 惯例），改 `{status}`。
8. **task 8.3 session 冻结**：v0.1 简化为每个 run 都调 Retrieve（无 mem_snapshot Redis 缓存），fact 池小成本可接受。

### migration 0012（plan 原说"无 migration"，实际必须）

0004 的 `chk_am_memory_type` CHECK 只允许 `preference/knowledge/context/behavior/goal/fact/identity`，与 spec 的 6 个 context 类型（work_context 等）冲突。新增 **migration 0012** 放宽 CHECK 允许两套类型并存。注：a2a/eval worktree 各自占 0012/0013，合并时手工改序号。

### 提取模型

`extraction_model` 配置 team_models.id，worker 启动时 `LoadEinoModel` 加载；空则禁用提取（仅入队不 drain）。v0.1 不支持"用 Agent 自带 model"（extractor 在 run 外无 agent context）。

