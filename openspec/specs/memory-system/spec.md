# memory-system Specification

## Purpose

pheromoneai 的双层记忆系统：
1. **eino Checkpoint**：单 thread 内的对话上下文持久化（已由 `worker-eino` spec 覆盖 CheckpointStore 实现）
2. **跨会话记忆提取**：通过 Redis Sorted Set 分布式防抖队列，将多 Pod 收到的对话上下文合并后批量提取到 `agent_memories` 表

记忆按 `(uid, agent_id)` 分组：每个用户在每个 Agent 下独立的记忆库；分为 6 个 context 字段（连贯叙事，全量注入）和 N 条 fact（碎片化，pgvector 混合检索 top-10）。

详细背景见 `docs/design/09-memory-extraction.md` 和 `docs/design/08-database-schema.md § 8.3.5 / § 8.10`。
## Requirements
### Requirement: agent_memories 表数据模型

系统 SHALL 使用 `agent_memories` 表统一存储 context 字段和 fact 类记忆，按 `(uid, agent_id, memory_type, content_md5)` 唯一约束去重。

完整 DDL 见 `docs/design/08-database-schema.md § 8.3.5`，关键字段：

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| id | BIGSERIAL | 是 | 自增主键 |
| uid | VARCHAR(64) | 是 | C 端统一用户标识（来自 `user_mappings`） |
| agent_id | VARCHAR(64) | 是 | 外键，ON DELETE CASCADE |
| memory_type | VARCHAR(32) | 是 | `work_context` / `personal_context` / `top_of_mind` / `recent_months` / `earlier_context` / `long_term_background` / `fact` |
| fact_category | VARCHAR(32) | 否 | 仅 fact 子分类：`preference` / `knowledge` / `context` / `behavior` / `goal` |
| content | TEXT | 是 | 记忆文本 |
| content_md5 | VARCHAR(32) | 是 | fact 类型为 md5(content)，context 类型固定 `"context"` |
| confidence | FLOAT | 否 | 默认 1.0 |
| embedding | VECTOR(1536) | 否 | 仅 fact 类型有值，context 为 NULL |
| source_thread_id | VARCHAR(64) | 否 | 来源 thread |
| access_count | INTEGER | 否 | 仅 fact 统计 |
| last_accessed_at | TIMESTAMPTZ | 否 | 仅 fact 统计 |
| created_at / updated_at / expires_at | TIMESTAMPTZ | — | 时间戳 |

约束：`UNIQUE (uid, agent_id, memory_type, content_md5)`

#### Scenario: 6 个 context 类型独立存储

- **WHEN** 系统初始化记忆表
- **THEN** 每个 `(uid, agent_id)` 组合 SHALL 最多有 6 行 `memory_type != 'fact'` 的记录
- **AND** 每行 `content_md5 = 'context'`（固定值，仅用于满足唯一约束）

#### Scenario: fact 类型独立去重

- **WHEN** 提取出新 fact `"用户偏好正式语气"`
- **THEN** 计算 `content_md5 = md5(content.strip().lower())`
- **AND** UPSERT 触发 `ON CONFLICT (uid, agent_id, memory_type='fact', content_md5) DO UPDATE SET confidence=EXCLUDED.confidence, updated_at=NOW()`

#### Scenario: pgvector 索引

- **WHEN** 系统初始化或当 fact 数量超过 10000
- **THEN** 创建 `CREATE INDEX ix_am_embedding ON agent_memories USING hnsw (embedding vector_cosine_ops) WHERE memory_type = 'fact'`
- **AND** 数量较少时（< 10K）暴力扫描即可，不强制建索引

---

### Requirement: Redis 防抖队列设计

系统 SHALL 使用 Redis Sorted Set `memory:queue` 作为分布式记忆提取队列，多 Pod 共用，通过 `ZADD` 自动去重 + `ZREM` 原子认领实现防抖。

| Key | 类型 | 用途 |
|-----|------|------|
| `memory:queue` | Sorted Set | 调度队列，member = `{uid}:{agent_id}`，score = 下次最早处理时间 |
| `memory:ctx:{uid}:{agent_id}:{thread_id}` | String (JSON) | 对话上下文暂存，TTL 300s |

#### Scenario: 同一用户多次入队自动合并

- **WHEN** Pod A 在 t=0 调用 `ZADD memory:queue {0 + 30} "u1:agent-rewriter"`
- **AND** Pod B 在 t=5 又调用 `ZADD memory:queue {5 + 30} "u1:agent-rewriter"`
- **THEN** Sorted Set 中 member `"u1:agent-rewriter"` 仅一条
- **AND** score 被更新为 35（防抖窗口重置）

#### Scenario: 多 Pod 并发认领防止重复

- **WHEN** Pod A 和 Pod B 同时 `ZRANGEBYSCORE memory:queue 0 {now}` 都拿到 `"u1:agent-rewriter"`
- **THEN** Pod A 先执行 `ZREM memory:queue "u1:agent-rewriter"` 返回 1 → 处理
- **AND** Pod B 后执行 `ZREM` 返回 0 → 跳过
- **AND** 同一时刻该 member 仅被一个 Pod 处理

---

### Requirement: 记忆提取流程

系统 SHALL 通过 eino callback Handler 或 adk Middleware 在每个 run 完成后入队，由 Worker 后台 goroutine 轮询提取。

#### Scenario: run 完成入队

- **WHEN** run 进入终态 success
- **THEN** MemoryMiddleware（eino callback / adk Middleware）依序：
  1. 从 eino state 过滤出 user + 最终 AI 回复消息（不含工具调用中间步骤）
  2. 截断保护：最多 10 条消息、每条 ≤5000 字
  3. `SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX 300`
  4. `ZADD memory:queue {now + debounce_seconds} "{uid}:{agent_id}"`
- **AND** debounce_seconds 默认 30，可在 `config.yaml` 配置

#### Scenario: 提取 goroutine 主循环

- **GIVEN** 每个 Worker 进程启动一个 goroutine 持续轮询
- **WHEN** goroutine 触发轮询
- **THEN** 执行：
  1. `ZRANGEBYSCORE memory:queue 0 {now} LIMIT 0 5` 取最多 5 个到期 member
  2. 对每个 member：
     - `ZREM memory:queue {member}` → 抢到（返回 1）才往下
     - 解析 member 拿到 `(uid, agent_id)`
     - 查询所有 `memory:ctx:{uid}:{agent_id}:*` key，合并上下文（最近一次对话即可）
     - 调 LLM 提取记忆（详见下条 Requirement）
     - `UPSERT INTO agent_memories`
     - `DEL memory:ctx:{uid}:{agent_id}:*`
  3. sleep `poll_interval_base ± poll_interval_jitter` 后再次轮询（默认 30s ± 10s）

#### Scenario: 上下文丢失跳过

- **WHEN** ZREM 成功但 `GET memory:ctx:...` 返回 nil（Redis 重启或 TTL 过期）
- **THEN** 跳过此次提取，不写 `agent_memories`
- **AND** 不把 member 放回队列，等下次用户发消息时重新入队

#### Scenario: 提取失败不阻塞

- **WHEN** LLM 提取调用失败或 JSON 解析错误
- **THEN** 跳过此次提取，记录 WARN 日志
- **AND** 不重试、不放回队列（避免死循环）
- **AND** 下次用户发消息时重新入队

---

### Requirement: LLM 记忆提取

系统 SHALL 调用 LLM 增量更新记忆：context 字段整体重写，fact 增量去重、提高置信度。

#### Scenario: 提取 Prompt 构造

- **WHEN** 提取协程拿到上下文
- **THEN** 先 SELECT 最近 50 条已有记忆作为去重参考：
```sql
SELECT id, memory_type, content, confidence
FROM agent_memories
WHERE uid = $uid AND agent_id = $aid
ORDER BY updated_at DESC LIMIT 50
```
- **AND** 将"已有记忆 + 本次对话"作为 Prompt 输入，要求 LLM 返回 JSON：
```json
{
  "topOfMind": {"summary": "...", "shouldUpdate": true},
  "facts": [
    {"content": "...", "category": "preference", "confidence": 0.92, "update_existing": null},
    {"content": "...", "category": "preference", "confidence": 0.95, "update_existing": "id_7"}
  ]
}
```

#### Scenario: Context 字段重写

- **WHEN** LLM 返回 `topOfMind.shouldUpdate=true`
- **THEN** UPSERT `agent_memories` 行，`memory_type='top_of_mind'`, `content_md5='context'`, `content=summary`
- **AND** 5 个其他 context 字段（work_context / personal_context / recent_months / earlier_context / long_term_background）同样处理

#### Scenario: Fact 增量去重

- **WHEN** LLM 返回 facts 数组
- **THEN** 遍历每条：
  - `update_existing=null`：调 Embedding API 向量化 content，UPSERT 新行
  - `update_existing="id_X"`：UPDATE 现有行的 confidence（不创建新行）
- **AND** UPSERT 触发 content_md5 唯一约束自动去重（第三层防护）

---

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

### Requirement: 记忆检索

系统 SHALL 在 Agent 启动时检索记忆并注入 Prompt：context 全量 6 条，fact 通过混合搜索（关键词 + 向量 + RRF 融合）取 top-10。

#### Scenario: Context 全量加载

- **WHEN** Worker 加载 Agent
- **THEN** 执行：
```sql
SELECT memory_type, content
FROM agent_memories
WHERE uid = $uid AND agent_id = $aid AND memory_type != 'fact'
```
- **AND** 最多 6 行，直接注入系统 Prompt

#### Scenario: Fact 混合搜索

- **WHEN** 同一 session 开始时（仅一次，不是每轮）
- **THEN** 取用户首条消息原文作为 query_text
- **AND** 并行执行：
  - 关键词搜索：`to_tsvector('simple', content) @@ plainto_tsquery(...)` LIMIT 30
  - 向量搜索：`embedding <=> embed(query_text)` LIMIT 30
- **AND** RRF (Reciprocal Rank Fusion) 融合两路结果
- **AND** 按 `confidence * recency_weight` 加权排序，取 top-10
- **AND** 注入 Prompt

#### Scenario: 不重排序

- **GIVEN** v0.1 fact 池小（<200 条），事实短且语义独立
- **THEN** 系统 SHALL NOT 使用 cross-encoder 重排序
- **AND** pgvector 直接 top-10 已足够（详见 D9 §9.13.2）

#### Scenario: session 内冻结快照

- **WHEN** session 进行中（多轮对话）
- **THEN** 已检索的记忆在整个 session 中**不再重新检索**
- **AND** 避免每轮记忆漂移导致 LLM 困惑

---

### Requirement: Embedding 模型

系统 SHALL 支持配置 Embedding 模型，默认 OpenAI `text-embedding-3-small`（1536 维），支持本地 BGE-M3 兜底。

#### Scenario: 默认配置

- **WHEN** `config.yaml` 未指定 `memory.retrieval.embedding_model`
- **THEN** 使用 `text-embedding-3-small`，维度 1536

#### Scenario: 缓存 Embedding

- **WHEN** 多次对同一 content 调用 Embedding
- **THEN** 系统 SHALL 提供可选 Redis 缓存 `embed:{content_md5}`
- **AND** TTL 7 天，避免重复调用 Embedding API

---

### Requirement: 配置项

系统 SHALL 在 `config.yaml` 的 `memory` 段提供以下配置：

```yaml
memory:
  enabled: true
  debounce_seconds: 30                # 防抖窗口，决定 Sorted Set score 偏移
  redis_url: "redis://redis-service:6379/0"
  poll_interval_base: 30.0
  poll_interval_jitter: 10.0
  context_ttl: 300                    # 上下文 Redis TTL，需 > debounce_seconds
  max_facts: 100                      # 单 (uid,agent_id) 最多保留 fact 数（超出按 confidence 淘汰）
  injection_enabled: true
  max_injection_tokens: 2000

  retrieval:
    backend: "vector"                 # 或 "full" 早期阶段
    top_k: 10
    embedding_model: "text-embedding-3-small"
    embedding_dimensions: 1536
    reranker:
      enabled: false

  fact_retention:
    max_per_user_agent: 100
    days: 90                          # 超过 N 天未访问的低置信度 fact 淘汰
```

#### Scenario: context_ttl > debounce_seconds 校验

- **WHEN** Worker 启动校验配置
- **AND** `context_ttl <= debounce_seconds`
- **THEN** 进程退出码 2，错误信息 `context_ttl must be greater than debounce_seconds`

---

### Requirement: 记忆清理

系统 SHALL 通过 CronJob 定期清理过期记忆，避免无限增长。

#### Scenario: 数量上限淘汰

- **WHEN** CronJob 每日运行
- **THEN** 对每个 `(uid, agent_id)` 组合：
  - COUNT(*) WHERE memory_type='fact' > `max_per_user_agent`（默认 100）
  - 删除超出部分，按 `confidence ASC, last_accessed_at ASC` 淘汰
- **AND** 写 INFO 日志记录清理数量

#### Scenario: 时效淘汰

- **WHEN** CronJob 扫描 fact
- **AND** `last_accessed_at < NOW() - INTERVAL '90 days'` 且 `confidence < 0.7`
- **THEN** DELETE 该行

#### Scenario: 显式过期

- **WHEN** 记忆带 `expires_at`
- **AND** `expires_at < NOW()`
- **THEN** DELETE

---

### Requirement: 降级——Redis 不可用

系统 SHALL 在 Redis 不可达时降级为 Worker 进程内队列模式，保证不丢失记忆数据；恢复后自动切回分布式模式。

#### Scenario: ZADD 失败降级

- **WHEN** MemoryMiddleware 调用 ZADD 失败 N 次
- **THEN** 切换为本地 timer 模式：在当前 Worker 进程内启动 30s 定时器
- **AND** 30s 后直接调 LLM 提取并写入 PG
- **AND** 此时多 Pod 间无防抖（可能重复提取），但 `UNIQUE (uid, agent_id, memory_type, content_md5)` 约束防止数据重复

#### Scenario: 提取协程降级

- **WHEN** ZRANGEBYSCORE 连续失败 >10 次
- **THEN** 提取协程切换为本地队列模式
- **AND** 5 分钟后再次尝试连接 Redis

---

### Requirement: 提取 API（管理与调试）

系统 SHALL 提供管理 API 让 Agent Admin 查看、清空、手工触发记忆提取。

#### Scenario: 查看用户记忆

- **WHEN** Agent Admin GET `/api/agents/{name}/memories?uid={uid}`
- **THEN** 返回该 (uid, agent_id) 下所有记忆，按类型分组
- **AND** 不返回 embedding 字段（仅返回 content、confidence、updated_at 等）

#### Scenario: 清空用户记忆

- **WHEN** Agent Admin DELETE `/api/agents/{name}/memories?uid={uid}`
- **THEN** DELETE FROM `agent_memories` WHERE `uid = ?` AND `agent_id = ?`
- **AND** 写审计日志

#### Scenario: 手工触发提取

- **WHEN** Agent Admin POST `/api/agents/{name}/memories/extract?uid={uid}`
- **THEN** 立即 `ZADD memory:queue {now} "{uid}:{agent_id}"`（score=now 立即到期）
- **AND** 返回 202 Accepted

---

### Requirement: 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `memory_enqueue_total` | Counter | agent_id | 入队次数 |
| `memory_extract_total` | Counter | agent_id, status | 提取次数（success/skipped/failed） |
| `memory_extract_duration_seconds` | Histogram | — | 提取耗时 |
| `memory_queue_size` | Gauge | — | Sorted Set 当前 member 数 |
| `memory_dedup_layer_hits_total` | Counter | layer | 各层去重命中次数（llm/vector/md5） |
| `memory_embedding_calls_total` | Counter | model | Embedding API 调用次数 |

#### Scenario: 指标采集

- **WHEN** 入队 / 提取 / 去重 触发
- **THEN** 对应指标 SHALL 自增或观测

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

### Requirement: Memory 数量与时效淘汰 CronJob

系统 SHALL 提供 `memory_retention` cronjob 每日扫描超过 max_per_user_agent 上限或超 days 未访问且 confidence 低的 fact 物理删除。

#### Scenario: 数量上限淘汰 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM agent_memories
WHERE id IN (
    SELECT id FROM (
        SELECT id, ROW_NUMBER() OVER (
            PARTITION BY uid, agent_id
            ORDER BY confidence DESC, last_accessed_at DESC NULLS LAST
        ) AS rn
        FROM agent_memories
        WHERE memory_type = 'fact'
    ) ranked
    WHERE rn > $1
)
RETURNING id;
```
- **AND** $1 = `config.cronjobs.memory_max_per_user_agent`（默认 100）
- **AND** metric `cronjob_memories_pruned_total{reason="count"}` += 影响行数

#### Scenario: 时效淘汰

- **WHEN** 数量淘汰后
- **THEN** 执行：
```sql
DELETE FROM agent_memories
WHERE memory_type = 'fact'
  AND confidence < 0.7
  AND ((last_accessed_at IS NOT NULL AND last_accessed_at < NOW() - INTERVAL '90 days')
       OR (last_accessed_at IS NULL AND created_at < NOW() - INTERVAL '90 days'))
RETURNING id;
```
- **AND** metric `cronjob_memories_pruned_total{reason="age"}` += 影响行数

#### Scenario: 显式过期

- **WHEN** 任务最后
- **THEN** 执行：
```sql
DELETE FROM agent_memories WHERE expires_at IS NOT NULL AND expires_at < NOW();
```
- **AND** metric `cronjob_memories_pruned_total{reason="explicit"}` += 影响行数

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 3 * * *"`（每日凌晨 3 点）

### Requirement: Memory 向量去重 CronJob

系统 SHALL 提供 `memory_vector_dedup` cronjob 每日扫描每 (uid, agent_id) 的 fact，两两计算 cosine similarity > 0.95 时保留 confidence 高的，删除低的。

#### Scenario: 流程

- **WHEN** cronjob 触发
- **THEN** 依序：
  1. SELECT DISTINCT uid, agent_id FROM agent_memories WHERE memory_type='fact'
  2. 对每对 (uid, agent_id)：
     - SELECT id, embedding, confidence FROM agent_memories WHERE uid=? AND agent_id=? AND memory_type='fact'
     - 两两计算 cosine similarity
     - similarity > 0.95 → DELETE 较低 confidence 那条
- **AND** metric `cronjob_memory_dedup_removed_total` += 总删除数

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.memory_vector_dedup_threshold` 设为 0.92
- **THEN** 改用此阈值

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"30 3 * * *"`（每日凌晨 3:30，在 memory_retention 之后）

