# Change: 跨会话记忆系统

## Why

`memory-system` spec 定义了双层记忆：

1. eino Checkpoint（单 thread 上下文）— 已由 `add-worker-with-eino` 的 PG CheckpointStore 实现
2. 跨会话记忆提取 — 通过 Redis Sorted Set 防抖队列 + LLM 提取 + pgvector 混合检索

本 proposal 实现第二层完整链路：

- MemoryMiddleware（eino callback 或 adk Middleware）：run 完成入队
- 后台 goroutine 轮询 Sorted Set + 原子认领 + 调 LLM 提取
- 三层去重：LLM 主动 + 向量相似度 + content_md5
- 检索：context 全量 + fact RRF 混合搜索
- 管理 API：查看 / 清空 / 手工触发
- 配置 + 监控

完成本 proposal 后 Agent 可跨 session 记住用户偏好（如"用户偏好正式语气"），这是 v0.1 区别于"无状态聊天"的关键差异化能力。

## What Changes

- 新增 `internal/memory` 包：
  - `middleware.go`：MemoryMiddleware（eino callback）run 完成入队
  - `queue.go`：Redis Sorted Set 操作 + 原子认领
  - `extractor.go`：LLM 提取 + UPSERT
  - `retriever.go`：检索（混合搜索 RRF）
  - `embedding.go`：Embedding API 客户端 + 缓存
  - `dedup.go`：三层去重
- 新增提取后台 goroutine（在 Worker 启动）
- 新增 `internal/store/pg/queries/memories.sql`
- 新增管理 API handler
- 集成到 Runner.Execute：开始时调 retriever 注入 Prompt + 结束时通过 callback 入队
- 4 个 default Embedding Provider：OpenAI text-embedding-3-small / BGE-M3 / 自定义
- 6 个 Prometheus 指标
- 配置 + 启动校验（context_ttl > debounce_seconds）

## Impact

- 影响 spec：`memory-system` ADDED Requirements（middleware 触发条件、提取 goroutine 主循环细节、Embedding 缓存、降级模式、API 装配）
- 影响代码：
  - 新建 `internal/memory/{middleware,queue,extractor,retriever,embedding,dedup}.go`
  - 新建 `internal/memory/embeddings/{openai.go,bge_m3.go}`
  - 新建 `internal/gateway/handler/memory_handler.go`
  - 新建 `internal/store/pg/queries/memories.sql`
  - 修改 `internal/worker/runner.go`：执行前调 retriever，执行后注册 MemoryMiddleware
  - 修改 `cmd/worker/main.go`：启动提取 goroutine

## Dependencies

- `add-schema-agents`（agent_memories 表 + pgvector + HNSW 索引）
- `add-model-management`（Embedding Provider 接口复用 LLMProvider）
- `add-worker-with-eino`（Runner 加载 + callback hook）
- `add-streambridge-redis`（Redis 连接池）
- `bootstrap-postgres-and-redis`

## Non-goals

- 不实现"用户主动写记忆"（v0.2）
- 不实现 cross-encoder 重排序（spec 明确 v0.1 不做）
- 不实现"agent 给用户群体的共享记忆"（仅 per uid+agent_id）
- 不实现实时记忆增长可视化（v0.2 UI proposal）
- 不实现"提示用户允许记忆"的隐私通知（产品决策，v0.2）
- 不实现"按时间窗口检索"（如"上周用户偏好"，v0.2）
- 不实现"记忆冲突检测"（如 LLM 提取出"喜欢正式" + "喜欢随意" 矛盾，依赖 LLM 自己处理）
