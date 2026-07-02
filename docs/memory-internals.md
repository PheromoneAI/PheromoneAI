# Memory System Internals

pheromoneai 的双层记忆系统：

1. **eino Checkpoint**（单 thread 上下文）— 由 `add-worker-with-eino` 的 PG `CheckPointStore` 实现，`checkpoint id = thread_id`，保留同一 thread 内的多轮对话状态。
2. **跨会话记忆提取**（本文档）— 通过 Redis Sorted Set 防抖队列 + LLM 提取 + pgvector 混合检索，让 Agent 跨 session 记住用户偏好。

记忆按 `(uid, agent_id)` 分组，存于 `agent_memories` 表（migration 0004）：

- **6 个 context 字段**（`work_context` / `personal_context` / `top_of_mind` / `recent_months` / `earlier_context` / `long_term_background`）：连贯叙事，全量注入系统 Prompt。每个 `(uid, agent_id, memory_type)` 一行，`content_md5` 固定为 `'context'`。
- **N 条 fact**：碎片化事实，pgvector 混合检索 top-K。`content_md5 = md5(content.strip().lower())` 做精确去重，`embedding VECTOR(1536)`（OpenAI text-embedding-3-small 维度）。

## 架构

```
run success ──► MemoryMiddleware.OnRunEnd
                  │  过滤 user+assistant 消息 + 截断(10条/5000字)
                  │  SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX 300
                  └─ ZADD memory:queue {now+30} "{uid}:{agent_id}"   ◄─ 防抖合并
                                                                       │
ExtractorLoop goroutine (每 30s±10s)                                   │
   ZRANGEBYSCORE memory:queue 0 {now} LIMIT 5  ────────────────────────┘
   │  逐个 ZREM（返回 1 才认领，多 Pod 原子互斥）
   │  SCAN memory:ctx:{uid}:{agent_id}:* → GET 合并对话
   │  SELECT 最近 50 条已有记忆（去重参考）
   │  调 LLM 提取（返回结构化 JSON）
   │  UPSERT context + fact（fact 调 Embedder 向量化）
   └ DEL memory:ctx:* keys

run 开始 ──► Retriever.Retrieve(uid, agent_id, first_user_message)
              并行: context 全量(6行) + keyword(to_tsvector) + vector(<=>)
              RRF 融合(k=60) → confidence × recency_weight 加权 → top-10
              渲染成 ## Memory 段追加到 SOUL
```

## 防抖队列（Redis Sorted Set）

`memory:queue` 是多 Pod 共用的分布式队列：

- **member** = `"{uid}:{agent_id}"`，**score** = 下次最早处理时间（`now + debounce_seconds`，默认 30s）。
- **入队合并**：`ZADD` 更新已有 member 的 score，同一用户连续发消息只重置计时器，不重复入队。
- **原子认领**：`ZRANGEBYSCORE 0 {now} LIMIT 5` 拿到期 member，逐个 `ZREM`。`ZREM` 返回 1 表示抢到，0 表示已被别 Pod 抢（跳过）。无需 Lua 脚本——`ZREM` 本身原子。

`memory:ctx:{uid}:{agent_id}:{thread_id}` 暂存对话上下文（JSON），TTL 300s（必须 > debounce_seconds，启动校验）。

## 三层去重

| 层 | 机制 | 触发 |
|----|------|------|
| 1. LLM 主动 | Prompt 含"已有记忆: [id_7] ..."，LLM 通过 `update_existing:"id_X"` 标识合并 | 每次提取 |
| 2. 向量相似度 | `DeduplicateByVectorSimilarity(threshold=0.95)`，两两 cosine，保留高 confidence 的 | Phase 10 cronjob（helper 已提供） |
| 3. MD5 精确 | `UNIQUE(uid, agent_id, memory_type, content_md5)` + `ON CONFLICT DO UPDATE` | 每次 UPSERT |

## 检索（混合搜索 RRF）

`Retrieve` 并行执行三路：

- **context 全量**：`SELECT WHERE memory_type != 'fact'`（最多 6 行），直接注入。
- **关键词搜索**：`to_tsvector('simple', content) @@ plainto_tsquery(...)` + `ts_rank`，LIMIT 30。
- **向量搜索**：`embedding <=> query_vec`（pgvector cosine 距离），LIMIT 30。

**RRF 融合**：`score = sum(1/(k + rank))`，k=60（论文默认）。只看排名不看具体 score，对 keyword/vector 不同 score 尺度鲁棒。

**加权**：`final = rrf_score × confidence × recency_weight`，`recency_weight = 1/(1 + days_since_accessed × 0.01)`（0 天=1.0，30 天≈0.77，90 天≈0.53）。取 top-10。

v0.1 不做 cross-encoder 重排序（fact 池 <200，pgvector top-10 已足够）。

## Embedding

`Embedder` 接口（`Embed` / `BatchEmbed` / `Model`），返回 `[]float32` 匹配 pgvector。两个 provider（`internal/memory/embeddings`）：

- **OpenAI** `text-embedding-3-small`（1536 维，默认）：直连 `/v1/embeddings`，Bearer auth。
- **BGE-M3**：本地 HTTP server（OpenAI 兼容端点），无 auth。需配置 base URL；维度需与 schema VECTOR(1536) 一致（BGE-M3 默认 1024，需先改 schema）。

Redis 缓存 `embed:{content_md5}`（JSON `[]float32`，TTL 7 天），命中跳过 API 调用。缓存 best-effort，Redis 错误降级直调。

## 入队前过滤（MemoryMiddleware）

| 场景 | 行为 |
|------|------|
| 普通 run success | 入队 |
| run failed / cancelled | 不入队（对话未完成） |
| sandbox run（`metadata.sandbox=true`） | 不入队（避免污染生产记忆） |
| eval run（`thread_id` 前缀 `eval-`） | 不入队（评估隔离） |
| uid 缺失 | 不入队（无法关联用户，Debug 日志） |

runner 在 `finishRun` 的 success 分支调用 `OnRunEnd`，guard 在 runner 侧（sandbox/eval/uid）+ middleware 内（uid/eval）双重。

## 降级

v0.1 降级模式（Redis 不可达→local-timer）**deferred 到 v0.2**。ZADD 失败仅 WARN + `memory_enqueue_total{status="error"}` + 丢弃，下次用户消息重新入队。`UNIQUE` 约束保证数据正确性。Redis 宕机是更广泛的平台问题（streambridge cancel 通道也会死）。

## 配置

```yaml
memory:
  enabled: true
  debounce_seconds: 30          # 防抖窗口
  poll_interval_base: 30.0      # ExtractorLoop 轮询基准
  poll_interval_jitter: 10.0
  context_ttl: 300              # memory:ctx:* TTL，必须 > debounce_seconds
  max_facts: 100
  injection_enabled: true
  max_injection_tokens: 2000
  extraction_model: "tm_xxx"    # team_models.id，空则禁用提取（仅入队）
  retrieval:
    backend: "vector"
    top_k: 10
    embedding_provider: "openai"     # openai / bge_m3
    embedding_model: "text-embedding-3-small"
    embedding_dimensions: 1536       # schema 锁定
    embedding_api_key: ""            # env-only secret（PHEROMONEAI_MEMORY_RETRIEVAL_EMBEDDING_API_KEY）
    embedding_base_url: ""
    rrf_k: 60
  fact_retention:
    max_per_user_agent: 100
    days: 90
```

启动校验（worker 组件，`memory.enabled=true` 时）：

- `context_ttl > debounce_seconds`，否则 exit 2。
- `embedding_dimensions == 1536`（schema 锁定），否则 exit 2。

## 指标

| 指标 | 类型 | 标签 |
|------|------|------|
| `memory_enqueue_total` | Counter | status |
| `memory_extract_total` | Counter | status (success/skipped/failed) |
| `memory_extract_duration_seconds` | Histogram | — |
| `memory_queue_size` | Gauge | — |
| `memory_dedup_layer_hits_total` | Counter | layer (llm/vector/md5) |
| `memory_embedding_calls_total` | Counter | model |

`agent_id` 高基数标签**故意排除**（跟随 `worker.Metrics` 惯例）。

## 关键文件

| 文件 | 职责 |
|------|------|
| `internal/memory/store.go` | `Store` 接口（consumer-side）+ 领域类型 |
| `internal/memory/queue.go` | Redis Sorted Set 防抖队列 |
| `internal/memory/middleware.go` | `MemoryMiddleware` 入队 hook |
| `internal/memory/extractor.go` | `ExtractorLoop` + `ExtractAndStore` |
| `internal/memory/extractor_eino.go` | eino LLM adapter |
| `internal/memory/retriever.go` | 混合检索 + RRF + 渲染 |
| `internal/memory/dedup.go` | RRF + recency + 向量去重 |
| `internal/memory/embedding.go` | `Embedder` 接口 + Redis 缓存 |
| `internal/memory/embeddings/{openai,bge_m3}.go` | provider 实现 |
| `internal/memory/metrics.go` | Prometheus 指标 |
| `internal/memory/handler/` | 管理 API |
| `internal/store/pg/memory_store.go` | `Store` 的 PG 实现 |
| `internal/store/pg/queries/memories.sql` | sqlc 查询 |
| `internal/worker/runner.go` | `SetMemoryDeps` + 注入/入队 hook |
