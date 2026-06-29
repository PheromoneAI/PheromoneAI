# Spec Delta: memory-system

## ADDED Requirements

### Requirement: MemoryMiddleware 入队规则

系统 SHALL 在 run 进入终态 success 时通过 MemoryMiddleware 入队，沙盒 / 评估 / uid 缺失场景不入队。

#### Scenario: 普通 run success 入队

- **WHEN** Runner 完成 run 且 status=success 且 metadata_json.sandbox != true 且 thread_id 不以 "eval-" 开头
- **AND** runs.metadata_json.uid 非空
- **THEN** MemoryMiddleware：
  1. 从 eino state 过滤 user + assistant 消息（不含工具中间步骤）
  2. 截断：最多 10 条 + 每条 ≤ 5000 字
  3. `SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX 300`
  4. `ZADD memory:queue {now + debounce_seconds} "{uid}:{agent_id}"`
- **AND** debounce_seconds 默认 30，可由 `config.memory.debounce_seconds` 配置

#### Scenario: sandbox 跳过

- **WHEN** metadata_json.sandbox = true
- **THEN** 不入队
- **AND** SHALL NOT 写 memory:ctx key

#### Scenario: eval 跳过

- **WHEN** thread_id 以 "eval-" 开头
- **THEN** 不入队

#### Scenario: uid 缺失跳过

- **WHEN** metadata_json.uid 为空字符串或 null
- **THEN** 不入队
- **AND** `slog.Debug("memory_skip_no_uid", run_id)`（不报错，外部 API 调用方未传 uid 是合法场景）

#### Scenario: failed / cancelled 不入队

- **WHEN** status ∈ {failed, cancelled, timeout}
- **THEN** 不入队（对话未完成）

### Requirement: 提取后台 goroutine

系统 SHALL 在每个 Worker 进程启动一个 ExtractorLoop goroutine，每 30s ± 10s 调 Claim 拿 5 个 member 处理。

#### Scenario: 轮询节奏

- **WHEN** Worker 启动
- **THEN** 启动 ExtractorLoop goroutine
- **AND** ticker = `base + rand.Float64() * jitter`（base=30s, jitter=10s）
- **AND** 每次 tick 调 `Claim(ctx, 5)` 拿最多 5 个 member

#### Scenario: 多副本分布式认领

- **WHEN** 多 Worker 副本同时 Claim
- **THEN** 每个 member 仅被一个 Worker 处理（ZREM 原子性保证）
- **AND** ZREM 返回 0 的 Worker 跳过该 member

#### Scenario: ctx 取消退出

- **WHEN** Worker shutdown ctx.Done()
- **THEN** ExtractorLoop 立即退出
- **AND** 正在处理的 member 完成当前 LLM 调用后退出

### Requirement: 上下文丢失跳过

系统 SHALL 在 ZREM 成功但 SCAN ctx keys 返回空时跳过提取，不重新入队。

#### Scenario: ctx 已过期

- **WHEN** Claim 拿到 member "u1:agent-A"
- **AND** SCAN `memory:ctx:u1:agent-A:*` 返回空
- **THEN** 跳过此次提取
- **AND** metric `memory_extract_total{status="skipped"}` +1
- **AND** SHALL NOT 重新入队（等下次用户发消息时重新入队）

### Requirement: LLM 提取 Prompt 与解析

系统 SHALL 调用 LLM 提取记忆，Prompt 含已有记忆参考 + 最近对话，要求 LLM 返回结构化 JSON。

#### Scenario: Prompt 构造

- **WHEN** ExtractAndStore 开始
- **THEN** 先 SELECT 最近 50 条已有 memories 作为参考
- **AND** Prompt 含"已有记忆 + 本次对话"
- **AND** 要求 JSON 结构：
```json
{
  "topOfMind": {"summary":"...", "shouldUpdate":bool},
  "facts": [
    {"content":"...", "category":"preference|knowledge|context|behavior|goal", "confidence":float, "update_existing":string|null}
  ]
}
```

#### Scenario: JSON 解析失败

- **WHEN** LLM 输出无法解析为目标 JSON
- **THEN** 跳过此次提取
- **AND** metric `memory_extract_total{status="failed"}` +1
- **AND** `slog.Warn("memory_extract_json_invalid", uid, agent_id)`

#### Scenario: Context UPSERT

- **WHEN** LLM 返回 topOfMind.shouldUpdate=true
- **THEN** UPSERT agent_memories：
  - memory_type='top_of_mind'
  - content_md5='context' (固定)
  - ON CONFLICT (uid, agent_id, memory_type, 'context') DO UPDATE SET content=EXCLUDED.content
- **AND** 其余 5 个 context 字段（work_context / personal_context / recent_months / earlier_context / long_term_background）同样处理

#### Scenario: Fact UPSERT

- **WHEN** LLM 返回 facts 数组
- **THEN** 对每条 fact：
  - update_existing IS NULL → 调 Embedder.Embed(content) → UPSERT 新行（content_md5 = md5(content.strip().lower())）
  - update_existing 非空 → UPDATE confidence 仅
- **AND** content_md5 唯一约束自动去重重复 fact

### Requirement: 检索（混合搜索）

系统 SHALL 在 thread 第一个 run 开始时调 Retrieve 拿到 memories 并注入 Prompt，session 内冻结快照。

#### Scenario: Retrieve 流程

- **WHEN** Retrieve(uid, agent_id, query_text) 调用
- **THEN** 并行：
  - SELECT context 字段（6 行）
  - Embedder.Embed(query_text)
  - 关键词搜索 to_tsvector('simple', content) @@ plainto_tsquery LIMIT 30
  - 向量搜索 embedding <=> embed LIMIT 30
- **AND** RRF 融合 (k=60)
- **AND** 按 confidence × recency_weight 加权
- **AND** 返回 context (全量) + fact top-10

#### Scenario: session 内冻结

- **WHEN** Runner 启动 thread 第一个 run
- **THEN** 调 Retrieve + 写 Redis `mem_snapshot:{thread_id}` TTL 1h
- **AND** 同 thread 后续 run 直接读 snapshot，不重新检索

#### Scenario: Embedding 缓存

- **WHEN** Embedder.Embed(text) 被调用
- **THEN** 计算 md5(text.strip().lower())
- **AND** 先查 Redis `embed:{md5}`，命中直接返回 float32[]
- **AND** 未命中调 Embedding API + 写缓存 TTL 7 天

### Requirement: 管理 API

系统 SHALL 提供管理 API 让 Agent Admin 查看 / 清空 / 手工触发用户记忆。

#### Scenario: GET 查看

- **WHEN** Agent Admin / Write / Read 调 GET `/api/agents/{name}/memories?uid={uid}`
- **THEN** 返回按 memory_type 分组的列表
- **AND** SHALL NOT 返回 embedding 字段（节省带宽 + 安全）

#### Scenario: DELETE 清空

- **WHEN** Agent Admin DELETE `/api/agents/{name}/memories?uid={uid}`
- **THEN** DeleteMemoriesByUserAgent SQL 删除所有该 (uid, agent_id) 记忆
- **AND** 写 `slog.Warn("memories_deleted", agent_id, uid, operator_user_id)` 审计
- **AND** 同步 DEL Redis `mem_snapshot:{thread_id}` 所有该 uid 的 thread snapshot（v0.1 简化：不强清，TTL 1h 自然失效）

#### Scenario: 手工触发提取

- **WHEN** Agent Admin POST `/api/agents/{name}/memories/extract?uid={uid}`
- **THEN** ZADD memory:queue score=now（立即到期）
- **AND** 返回 202

### Requirement: 启动校验

系统 SHALL 在启动期校验 `context_ttl > debounce_seconds`，否则进程退出。

#### Scenario: TTL 校验失败

- **WHEN** Worker 启动且 `context_ttl <= debounce_seconds`
- **THEN** `slog.Error("memory_context_ttl_invalid", context_ttl, debounce_seconds)`
- **AND** os.Exit(2)

#### Scenario: TTL 校验通过

- **WHEN** `context_ttl=300, debounce_seconds=30`
- **THEN** 启动继续

### Requirement: 降级模式

系统 SHALL 在 Redis 不可达时切换为 local timer 模式（单 Worker 内 30s 后直接提取），UNIQUE 约束保证数据正确性。

#### Scenario: ZADD 失败降级

- **WHEN** MemoryMiddleware 连续 N 次 ZADD 失败
- **THEN** 切 local mode：当前 Worker 内启 30s timer
- **AND** timer 到期直接调 ExtractAndStore（跳过队列）
- **AND** 多 Worker 间无防抖（可能重复提取），但 UNIQUE 约束防止数据重复
- **AND** `slog.Warn("memory_local_mode_active")`

#### Scenario: 5 分钟后重试

- **WHEN** 切 local mode 后 5 分钟
- **THEN** ExtractorLoop 尝试重连 Redis
- **AND** 连通 → 切回分布式模式

### Requirement: Embedding Provider 与 BGE-M3 兜底

系统 SHALL 默认使用 OpenAI text-embedding-3-small（1536 维），支持本地 BGE-M3 HTTP API 作为兜底，维度配置必须与 schema VECTOR(1536) 一致。

#### Scenario: 默认 OpenAI

- **WHEN** `config.memory.retrieval.embedding_model` 未指定或 = "text-embedding-3-small"
- **THEN** 用 OpenAI Embedding API
- **AND** 维度 1536

#### Scenario: BGE-M3 本地

- **WHEN** `embedding_model = "bge-m3"`
- **THEN** 调本地 HTTP API（配置 endpoint）
- **AND** BGE-M3 默认输出 1024 维，配置 dimensions 必须匹配 schema（schema 是 1536，BGE-M3 用户需要先改 schema）

#### Scenario: 维度校验

- **WHEN** Worker 启动
- **AND** config.memory.retrieval.embedding_dimensions ≠ pgvector schema dim
- **THEN** `slog.Error` + os.Exit(2)

### Requirement: Memory 指标

系统 SHALL 暴露以下 Prometheus 指标：

#### Scenario: 指标清单

- **WHEN** Worker / Gateway 启动
- **THEN** 注册：
  - `memory_enqueue_total{agent_id}` (Counter)
  - `memory_extract_total{agent_id, status}` (Counter，status ∈ success/skipped/failed)
  - `memory_extract_duration_seconds` (Histogram)
  - `memory_queue_size` (Gauge)
  - `memory_dedup_layer_hits_total{layer}` (Counter，layer ∈ llm/vector/md5)
  - `memory_embedding_calls_total{model}` (Counter)
- **AND** `agent_id` 高基数需评估（v0.1 < 1000 Agent 可接受）

## MODIFIED Requirements

### Requirement: 三层去重防护

系统 SHALL 实现三层去重：LLM 主动 + 向量相似度 + content_md5，覆盖不同失败模式。第二层（向量相似度）由 Phase 10 cronjob 接管，本 change 提供 `DeduplicateByVectorSimilarity` helper。

#### Scenario: 第一层 LLM 主动

- **WHEN** 调 LLM 提取
- **THEN** Prompt 中明确含"已有记忆: [id_7] '...'"
- **AND** LLM 通过 update_existing 标识合并旧 fact
- **AND** metric `memory_dedup_layer_hits_total{layer="llm"}` +1（命中合并时）

#### Scenario: 第二层向量相似度（cronjob）

- **GIVEN** Phase 10 cronjob 接管
- **WHEN** cronjob 调 `DeduplicateByVectorSimilarity(threshold=0.95)`
- **THEN** 扫描每 (uid, agent_id) 所有 fact，两两 cosine 比较
- **AND** 相似度 > 0.95 的 fact 对保留 confidence 高的，DELETE 低的
- **AND** metric `memory_dedup_layer_hits_total{layer="vector"}` +1

#### Scenario: 第三层 MD5 精确

- **WHEN** UPSERT fact 时完全相同 content
- **THEN** content_md5 唯一约束触发 ON CONFLICT DO UPDATE
- **AND** 不新增行
- **AND** metric `memory_dedup_layer_hits_total{layer="md5"}` +1
