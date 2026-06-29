# Tasks

## 1. 包结构

- [x] 1.1 新建 `internal/streambridge/` 目录，按职责分文件：
  - `types.go` — StreamEvent / 接口定义
  - `publisher.go` — Publisher 接口 + RedisPublisher
  - `subscriber.go` — Subscriber 接口 + RedisSubscriber
  - `batcher.go` — EventBatcher
  - `memory.go` — MemoryBackend
  - `sse.go` — SSE 帧序列化
  - `metrics.go` — Prometheus 指标
- [x] 1.2 公开类型清单：
```go
type StreamEvent struct {
    EntryID   string
    EventType string
    Data      []byte
}

type Publisher interface {
    Publish(ctx, runID, eventType string, data []byte) error
    PublishEnd(ctx, runID string, endData []byte) error
    PublishCancel(ctx, runID string) error
    Close() error
}

type Subscriber interface {
    Subscribe(ctx, runID, lastEventID string) (<-chan StreamEvent, error)
    SubscribeCancel(ctx, runID string) (<-chan struct{}, error)
    Close() error
}
```

## 2. RedisPublisher

- [x] 2.1 `RedisPublisher` 内部含 `EventBatcher` 单例（按 runID 分桶）
- [x] 2.2 `Publish(ctx, runID, eventType, data)`：
  - 调 `batcher.Add(runID, eventType, data)`
  - 不直接写 Redis
- [x] 2.3 EventBatcher 工作流：
  - 每个 runID 维护一个 channel + 一个 20ms ticker
  - 收到事件 push channel + 启动定时器（若未启动）
  - 20ms 窗口到达或 channel 满 100 条 → flush
  - flush：pipeline XADD 多条 + 一次 PUBLISH notify 含 latest entry_id
- [x] 2.4 `PublishEnd(ctx, runID, endData)`：
  - 立即 flush 该 runID 缓冲
  - XADD `end` 事件（不进缓冲）
  - PUBLISH notify
  - `SET run:{runID}:status "ended" EX 3600`
  - 清理 batcher 中该 runID 的状态
- [x] 2.5 `PublishCancel(ctx, runID)`：
  - `PUBLISH run:{runID}:cancel "cancel"`
  - 不 XADD（取消信号不进 Stream）

## 3. RedisSubscriber

- [x] 3.1 `Subscribe(ctx, runID, lastEventID)`：
  - 开 goroutine：
    1. SUBSCRIBE `run:{runID}:notify`
    2. lastEventID 缺省 → `0-0`
    3. 启动 XREAD 循环（non-blocking COUNT 100）
    4. 有新事件 → 推 channel
    5. 无新事件 → 等 Pub/Sub 消息（带 ctx.Done() select）
    6. 收到 `end` → 关闭 channel + UNSUBSCRIBE
  - 返回 receive-only channel
- [x] 3.2 `SubscribeCancel(ctx, runID)`：
  - SUBSCRIBE `run:{runID}:cancel`
  - 收到任意消息 → 写 channel
  - ctx 取消 → 关闭
- [x] 3.3 重连：Redis 断开时按 500ms / 1s / 2s / 4s / 8s 退避，max 10 次
- [x] 3.4 双重唤醒不漏事件：SUBSCRIBE 在 XREAD 前；XREAD 起点用 lastEventID 续传

## 4. EventBatcher 详细行为

- [x] 4.1 `Add(runID, eventType, data)`：非阻塞
- [x] 4.2 缓冲上限 1000 条/runID，超限 FIFO 丢弃最旧 + WARN 日志 + metric +1
- [x] 4.3 flush 用 Redis pipeline：
```
MULTI? 不用（XADD 单线程 server 端串行已保序）
pipeline.XADD k1 ... 
pipeline.XADD k1 ...
pipeline.PUBLISH ...
pipeline.EXPIRE ...
Exec
```
- [x] 4.4 flush 失败：保留缓冲（不清空），下次重试

## 5. 降级支持

- [x] 5.1 Redis 断开时 Publisher：
  - `Publish` 仍可调用，事件入 batcher 缓冲
  - 缓冲容量超时丢旧 + 计数
- [x] 5.2 Redis 断开时 Subscriber：
  - 进入指数退避重连
  - channel 不关闭（保留连接）
  - PG 不查询（spec 强约束）
- [x] 5.3 重连成功：
  - 重新 SUBSCRIBE
  - 重新 XREAD（lastEventID 续传）

## 6. PG 兜底查询

- [x] 6.1 Subscriber 内独立 goroutine 每 60s 检查：
  - 自最后收到事件以来超 60s 且 Redis 不可用
  - 调 `store.GetRunStatus(runID)` 一次
  - status ∈ {success, failed, cancelled, timeout} → 构造 fake end 事件推 channel + 关闭
- [x] 6.2 PG 兜底仅 60s 一次/run，避免轮询风暴

## 7. MemoryBackend

- [x] 7.1 `memory.go` 实现进程内 channel 通信：
  - 全局 map[runID] *runState
  - runState 含 events list + cond + subscribers list
- [x] 7.2 仅供开发期 `backend: memory` 配置使用
- [x] 7.3 启动期 WARN 提示「memory 后端不支持多进程」

## 8. SSE 帧序列化

- [x] 8.1 `FormatSSEFrame(StreamEvent) []byte`：
```
id: {EntryID}
event: {EventType}
data: {Data}

```
- [x] 8.2 多行 data 自动按 SSE 规范拆 `data:` 前缀
- [x] 8.3 `HeartbeatFrame() []byte` → `": heartbeat\n\n"`
- [x] 8.4 由 Gateway 调用，Streambridge 不直接写 HTTP（解耦）

## 9. 配置

- [x] 9.1 `internal/config/schema.go` 新增：
```yaml
stream_bridge:
  backend: "redis"
  reconnect:
    max_attempts: 10
    base_delay_ms: 500
    max_delay_ms: 8000
  batch:
    window_ms: 20
    max_buffer: 1000
  stream:
    maxlen: 5000
    ttl_seconds: 3600
```
- [x] 9.2 启动期校验：`window_ms ∈ [1, 200]`，`max_buffer ∈ [10, 10000]`

## 10. Prometheus 指标

- [x] 10.1 `streambridge_publish_total{event_type}` (Counter)
- [x] 10.2 `streambridge_publish_latency_seconds` (Histogram)
- [x] 10.3 `streambridge_subscribe_active` (Gauge)
- [x] 10.4 `streambridge_buffer_size` (Gauge，跨 runID 聚合)
- [x] 10.5 `streambridge_redis_disconnected_seconds_total` (Counter)

## 11. main 集成

- [x] 11.1 `cmd/worker/main.go`：
  - 读 `config.stream_bridge`
  - 实例化 `Publisher`
  - 注入 worker pool / runner
- [x] 11.2 `cmd/gateway/main.go`：
  - 实例化 `Subscriber`
  - 注入 SSE handler

## 12. 测试

- [x] 12.1 `publisher_test.go`：
  - 20ms 内 5 次 Publish → 单次 pipeline 写入 5 条
  - PublishEnd 立即 flush + 写 status
- [x] 12.2 `subscriber_test.go`：
  - lastEventID 续传：写 5 条，Subscribe lastEventID=第 2 条 → 仅收到 3-5
  - SUBSCRIBE 前后写入都能收到（双重唤醒）
- [x] 12.3 `batcher_test.go`：
  - 缓冲上限丢弃旧事件
  - Redis 断开期间缓冲不丢
- [x] 12.4 `memory_test.go`：
  - 单进程多订阅都能收到事件
- [x] 12.5 `sse_test.go`：
  - 多行 data 拆分正确
  - 心跳帧格式

## 13. 集成测试

- [x] 13.1 testcontainers Redis：
  - 完整 Publish → Subscribe → 收到事件
  - 断开 Redis 5s → 自动重连 → 续传不丢
  - PublishCancel → Subscriber.SubscribeCancel 收到信号
- [x] 13.2 mock PG store：60s 无事件后兜底查询返回 end

## 14. 文档

- [x] 14.1 docs/design 增补：StreamBridge 数据流时序图
- [x] 14.2 docs/operations.md：Redis 容量评估（每 run ~50KB × MAXLEN 5000）
