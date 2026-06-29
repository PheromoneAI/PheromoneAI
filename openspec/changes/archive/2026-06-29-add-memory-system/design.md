# Design Decisions

## 入队前过滤

| 场景 | 行为 |
|------|------|
| 普通 run success | 入队 |
| run failed / cancelled | 不入队（无完整对话） |
| sandbox run | 不入队（避免污染生产记忆） |
| eval run | 不入队（评估隔离） |
| uid 缺失 | 不入队（无法关联用户） |

通过 metadata_json 字段判断，逻辑集中在 MemoryMiddleware 的 OnRunEnd。

## debounce_seconds 选择

| 值 | 用户体验 |
|----|---------|
| 5s | 频繁提取，浪费 LLM 调用 |
| 30s | 平衡，对话停顿即提取 |
| 5min | 用户感知"忘了刚说的" |

**采纳**：30s。用户连续输入时不重复触发；停顿 30s 即视为对话告一段落。

## context_ttl > debounce 校验

`memory:ctx:*` TTL 必须严格大于 debounce_seconds，否则提取协程拿到 member 但 ctx 已过期。

启动期硬校验，配置错误直接退出（避免运行时发现）。

默认 300s vs 30s 留 10x 余量。

## ZREM 原子性

Redis ZREM 是原子的：

- Pod A 和 Pod B 同时 ZRANGEBYSCORE 都拿到 member M
- Pod A ZREM M → 返回 1（成功删除）
- Pod B ZREM M → 返回 0（已被删）
- Pod B 看到 0 后跳过

不用 Lua 脚本的原因：

- ZREM 已原子
- Lua 脚本调试复杂，增加运维心智
- 性能差异极小

## 提取耗时与回退策略

| LLM | 提取耗时（典型） |
|-----|----------------|
| Claude Sonnet | 2-4s |
| GPT-4 | 1-3s |
| Qwen Plus | 1-2s |

提取协程一次处理 5 个 member（batchSize=5），总耗时 5-20s。Worker 进程内并发 1（goroutine 串行，避免 LLM API 限流）。

失败不重试：

- LLM 偶发失败不应阻塞队列
- 用户下次发消息会重新入队
- 重试增加复杂度无收益

## 6 个 context 字段

spec 明确语义：

- `work_context` — 工作相关
- `personal_context` — 个人偏好
- `top_of_mind` — 当前关注
- `recent_months` — 近期事件
- `earlier_context` — 更早期
- `long_term_background` — 长期背景

每个 (uid, agent_id) 仅一行，UPSERT 整体替换。LLM 提取时返回结构化 JSON，平台映射写入。

不规范化为多行（如 "preference: 1, 2, 3"）：

- 文本叙事更适合 LLM 注入 Prompt
- 减少表行数（每 (uid, agent_id) 7-100 行控制）

## fact 与 embedding

每条 fact 独立向量化：

- content_md5 防同字符串重复
- embedding 用于混合检索的向量分支

embedding 维度 1536 由 schema 锁定。换 embedding model（如 BGE-M3 1024 维）需 migration。

实际项目中：

- 默认 OpenAI 1536（开发期）
- 生产视 LLM Provider 配套使用（如全 Qwen，可用 Qwen embedding）

## RRF 融合公式

```
score = sum(1 / (k + rank_in_each_search))
```

k=60（论文默认，本 proposal 沿用）。

| Doc | 关键词 rank | 向量 rank | RRF score |
|-----|------------|-----------|-----------|
| A | 1 | 5 | 1/61 + 1/65 ≈ 0.032 |
| B | 3 | 1 | 1/63 + 1/61 ≈ 0.032 |
| C | 10 | 不在 | 1/70 ≈ 0.014 |

RRF 不依赖具体 score 大小，只看排名，鲁棒。

## recency_weight

```
recency_weight = 1 / (1 + days_since_last_accessed * 0.01)
```

| days | recency_weight |
|------|---------------|
| 0 | 1.0 |
| 7 | 0.93 |
| 30 | 0.77 |
| 90 | 0.53 |

最终 score = `rrf_score × confidence × recency_weight`，按降序取 top-10。

不强归一化（pgvector 直接用，简单）。

## session 内冻结快照

每轮对话都检索会让 LLM 困惑（同一会话内记忆漂移）。v0.1 简化：

- Runner 在 thread 的第一个 run 调 Retrieve，结果存 thread 临时缓存（Redis `mem_snapshot:{thread_id}` TTL 1h）
- 后续 run 复用 snapshot

实现：Runner 进入 Execute 时先查 mem_snapshot，命中就用，未命中调 retrieve + 写 snapshot。

## fact 数量上限

`max_per_user_agent: 100` 是上限不是平均。典型用户 < 50 条。超过时 cronjob 按 confidence + last_accessed_at 淘汰最低的。

这是 Phase 10 cronjob 工作；本 proposal 仅约定 SQL。

## Embedding 缓存

```
key: embed:{content_md5}
value: float32[1536] JSON encoded
TTL: 7 days
```

命中率取决于 fact 内容相似度。开发期低，生产期高（重复 query 用户的 first message）。

未命中时调 Embedding API，写入缓存。

不实现：

- Memcache / GroupCache（Redis 已够）
- 持久化磁盘缓存（embedding 不是关键路径，重新算即可）

## 降级

ZADD / ZRANGEBYSCORE 失败时：

| 失败次数 | 行为 |
|---------|------|
| 1-N | 普通错误日志 + 重试 |
| N+1 | 切 local mode：单 Worker 内 timer 提取 |
| 之后 | 每 5 分钟检测 Redis 可用，恢复后切回分布式 |

local mode 缺点：多 Worker 间无防抖，可能重复提取 → 但 UNIQUE 约束防数据重复（性能浪费但正确性保证）。

## 提取模型选择

`extraction_model` 配置：

- 留空 → 使用 Agent 自带 model（Agent.model_name）
- 指定 team_models.id → 用该模型
- v0.2 可扩展到 Embedding 一起选

为何不强制平台统一模型：

- 不同 Agent 可能用不同 LLM 风格（一致语气更好）
- 用 Agent 自带模型避免额外计费维度

## 沙盒 / 评估隔离

沙盒 run 不入队是关键设计决策：

- 沙盒是开发者测试，对话内容可能是测试用例，不应进入用户记忆
- 评估同理

未来若需要"沙盒也记忆"（开发者自己用），加配置项 `memory.sandbox_enabled`。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| weaviate / qdrant / milvus | pgvector 已够 v0.1 |
| HNSW Go 实现 | 用 pgvector 内置 HNSW 索引 |
| cohere reranker | spec 明确 v0.1 不重排 |
| sentence-transformers | 用 OpenAI 或本地 BGE-M3 HTTP API |
| chromadb-go | pgvector 在 PG 里更整合 |
