# Change: Redis StreamBridge 实现

## Why

`redis-streambridge` spec 定义了 Worker → Redis → Gateway 的事件推流契约：Redis Stream 持久化 + Pub/Sub 唤醒 + 20ms 微批量 + 1 小时 TTL + Redis 挂时不打 DB 的降级原则。

本 proposal 实现 `streambridge` 包及其 `Publisher` / `Subscriber` 接口、Worker 微批量缓冲、Subscriber 消费循环、断线重连支持、降级与心跳兜底。

这是 Phase 6 三个 proposal 的基础：

- `add-worker-with-eino` 通过 Publisher 推事件
- `add-gateway-sse-and-sandbox` 通过 Subscriber 拉事件转 SSE

按职责单一原则，本 proposal **只**实现传输层 `streambridge` 包，不实现 Worker / Gateway 业务逻辑（由各自 proposal 接管）。

## What Changes

- 新增 `internal/streambridge` 包：
  - `Publisher` 接口 + `RedisPublisher` 实现（XADD + PUBLISH + MAXLEN + EXPIRE）
  - `Subscriber` 接口 + `RedisSubscriber` 实现（SUBSCRIBE + XREAD 循环）
  - `EventBatcher` 微批量缓冲（20ms 窗口 + 1000 条上限 + Redis 断时缓冲）
  - `MemoryBackend` 替代实现（开发期单进程，配置 `backend: memory`）
- 提供 `PublishEnd` / `PublishCancel` 语义封装（XADD + 状态标记 + 频道选择）
- 提供 SSE 帧序列化辅助 `FormatSSEFrame(StreamEvent) []byte`（给 Gateway 用）
- 实现 Subscriber 重连指数退避（500ms / 1s / 2s / 4s / 8s，max 10 次）
- 实现"60s 无事件 + Redis GET status 失败"后兜底查 PG 一次
- 暴露 5 个 Prometheus 指标
- 配置项 `stream_bridge.*` 进入 `config.yaml`

## Impact

- 影响 spec：`redis-streambridge` ADDED Requirements（Publisher / Subscriber 实现细节、内存后端、SSE 帧序列化、指数退避参数、PG 兜底查询）
- 影响代码：
  - 新建 `internal/streambridge/publisher.go`
  - 新建 `internal/streambridge/subscriber.go`
  - 新建 `internal/streambridge/batcher.go`
  - 新建 `internal/streambridge/memory.go`
  - 新建 `internal/streambridge/sse.go`
  - 新建 `internal/streambridge/metrics.go`
  - 修改 `internal/config/schema.go`：增 `StreamBridge` 配置段
  - 修改 `cmd/worker/main.go` / `cmd/gateway/main.go`：初始化 Publisher / Subscriber

## Dependencies

- `bootstrap-postgres-and-redis`（Redis 连接池）
- `bootstrap-config-and-logging`（config + slog）
- `add-schema-runs-and-runtime`（runs 表，PG 兜底查询用）

## Non-goals

- 不实现 Worker 调用 Publisher 的具体逻辑（`add-worker-with-eino`）
- 不实现 Gateway 调用 Subscriber 转 SSE 的具体路由（`add-gateway-sse-and-sandbox`）
- 不实现 cancel 信号的业务路径（`add-run-cancel-mechanism` 接管 PublishCancel 的入口）
- 不实现 run_events 表批量落库（`add-worker-with-eino` 处理 audit）
- 不实现 NATS / Kafka 替代后端（v0.2+）
- 不实现 Consumer Group / 分区消费（spec 已明确不用）
