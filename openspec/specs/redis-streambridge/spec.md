# redis-streambridge Specification

## Purpose

跨进程事件传输：Worker 通过 Redis Stream + Pub/Sub 把 Agent 执行事件推给 Gateway，Gateway 转 SSE 推给前端。支持断线重连、20ms 微批量缓冲、Redis 降级不打 DB 的设计原则。

详细背景见 `docs/design/06-redis-streambridge.md`。
## Requirements
### Requirement: Redis Key 布局

系统 SHALL 使用以下 Redis 数据结构，每个 run 占用 4 个 key。

| Key 模板 | 类型 | 用途 | TTL |
|---------|------|------|-----|
| `run:{run_id}:stream` | Stream | 事件持久化 + 断线重连回放 | 1 小时 |
| `run:{run_id}:notify` | Pub/Sub Channel | 实时唤醒 Gateway | — |
| `run:{run_id}:status` | String | 状态标记（如 `ended`），快速判断任务结束 | 1 小时 |
| `run:{run_id}:cancel` | Pub/Sub Channel | Gateway 通知 Worker 取消 | — |

约束：
- Stream `MAXLEN ~ 5000`，约 50 KB/run 内存上限
- Pub/Sub 仅传递信号（如 `latest_entry_id`），不传递事件数据
- 状态标记 SHALL 在 run 进入终态时通过 `SET run:{rid}:status "ended" EX 3600` 写入

#### Scenario: Stream key 写入

- **WHEN** Worker 调用 `streambridge.Publish(runID, eventType, data)`
- **THEN** 执行 `XADD run:{runID}:stream MAXLEN ~ 5000 * event {eventType} data_json {jsonBytes}`
- **AND** 紧接着 `PUBLISH run:{runID}:notify {latestEntryID}`
- **AND** 同时 `EXPIRE run:{runID}:stream 3600`（每次写入续期）

#### Scenario: 不使用 Consumer Group

- **GIVEN** Stream 设计场景
- **THEN** 系统 SHALL NOT 使用 Redis Stream Consumer Group
- **AND** 每个 Gateway 副本通过 `XREAD STREAMS` 独立消费
- **AND** 通过 Pub/Sub 唤醒避免 `XREAD BLOCK` 长轮询

---

### Requirement: StreamBridge 接口

系统 SHALL 提供 `streambridge` 包，封装 Worker 生产侧和 Gateway 消费侧的统一接口。

```go
package streambridge

type Publisher interface {
    Publish(ctx context.Context, runID, eventType string, data []byte) error
    PublishEnd(ctx context.Context, runID string, endData []byte) error
    PublishCancel(ctx context.Context, runID string) error
}

type Subscriber interface {
    Subscribe(ctx context.Context, runID, lastEventID string) (<-chan StreamEvent, error)
    SubscribeCancel(ctx context.Context, runID string) (<-chan struct{}, error)
}

type StreamEvent struct {
    EntryID   string
    EventType string  // token / thinking / tool_call / tool_result / interrupt / error / end
    Data      []byte  // JSON
}
```

#### Scenario: Publisher 调用方约定

- **WHEN** Worker 在 eino runner 处理过程中产生事件
- **THEN** 通过 `Publisher.Publish(ctx, runID, eventType, dataJSON)` 推送
- **AND** run 进入终态时调用 `PublishEnd(ctx, runID, endDataJSON)`
- **AND** `PublishEnd` 在内部按顺序：XADD `end` 事件 → PUBLISH notify → SET status="ended" EX 3600 → DEL Pub/Sub 订阅状态

#### Scenario: Subscriber 调用方约定

- **WHEN** Gateway 处理 SSE 连接请求 `GET /api/threads/{tid}/runs/{rid}/join`
- **THEN** 调用 `Subscriber.Subscribe(ctx, runID, lastEventID)` 拿到事件 channel
- **AND** `lastEventID` 来自请求头 `Last-Event-ID`（浏览器断线重连自动携带），为空时从 Stream 最早事件开始读

---

### Requirement: Worker 微批量缓冲

系统 SHALL 在 Worker 侧通过 20ms 窗口微批量合并事件后再 XADD + PUBLISH，避免高频小 IO 拖累 Redis。

#### Scenario: 批量合并

- **WHEN** Worker 在 20ms 内通过 `Publish()` 调用了 5 次
- **THEN** 内部 EventBatcher 缓存 5 个事件
- **AND** 20ms 窗口结束时一次性 `XADD` 5 条 entry（pipeline），并发送一次 PUBLISH

#### Scenario: 首 token 延迟可接受

- **WHEN** LLM 输出首 token
- **THEN** 推到 Redis 的延迟 ≤ 20ms（窗口期）
- **AND** 用户感知不明显（人眼阈值 ~50ms）

#### Scenario: run 终态强制 flush

- **WHEN** Worker 调用 `PublishEnd()`
- **THEN** EventBatcher 立即 flush 所有缓冲事件
- **AND** 然后写入 end 事件
- **AND** flush 最多等待 30s，超时则放弃剩余缓冲（最终结果仍在 PG `runs.output`）

#### Scenario: Redis 不可达时缓冲

- **WHEN** Redis 连接断开
- **THEN** EventBatcher 继续缓冲事件，不阻塞 eino runner
- **AND** 缓冲上限 1000 条，超限时丢弃最旧事件（FIFO）
- **AND** Redis 恢复后批量刷入

---

### Requirement: Gateway SSE 出口

系统 SHALL 在 Gateway 提供 SSE 端点，把 StreamBridge 事件转换为浏览器友好的 `text/event-stream` 帧。

#### Scenario: SSE 帧格式

- **WHEN** Gateway 从 Subscriber 收到 `StreamEvent`
- **THEN** 输出 SSE 帧：
```
id: {EntryID}
event: {EventType}
data: {Data}

```
（每帧以两个换行符结束）

#### Scenario: 心跳保活

- **WHEN** SSE 连接建立后
- **THEN** Gateway 每 15s 发送一次 `: heartbeat\n\n`（SSE 注释行）
- **AND** 保持代理/负载均衡器不超时断开

#### Scenario: 结束帧

- **WHEN** 收到 `end` 事件
- **THEN** 发送 `event: end\ndata: {...endPayload...}\n\n`
- **AND** 然后关闭连接

#### Scenario: 浏览器自动重连

- **WHEN** 网络断开后 EventSource 自动重连，请求头 `Last-Event-ID: abc-2`
- **THEN** Gateway 调用 `Subscribe(ctx, runID, "abc-2")`
- **AND** Subscriber 内部用 `XREAD STREAMS run:{rid}:stream abc-2` 回放 abc-2 之后的事件
- **AND** 客户端接续收到 abc-3、abc-4...

---

### Requirement: Subscriber 内部消费循环

系统 SHALL 在 Subscriber 内通过 Pub/Sub 唤醒 + Stream 读取的方式消费事件，避免长轮询。

#### Scenario: 启动流程

- **WHEN** `Subscribe(ctx, runID, lastID)` 被调用
- **THEN** 内部协程：
  1. SUBSCRIBE `run:{rid}:notify` 频道
  2. `lastID` 为空则从 `0-0` 开始读，否则从 `lastID` 开始
  3. 循环：XREAD STREAMS（非阻塞） → 有新事件则推 channel
  4. 没新事件则等待 Pub/Sub 消息（带 ctx 超时）
  5. ctx 取消或收到 end → 关闭 channel 并 UNSUBSCRIBE

#### Scenario: 双重唤醒避免漏事件

- **WHEN** Worker 先 XADD 后 PUBLISH
- **AND** Gateway 启动时先 SUBSCRIBE 后 XREAD
- **THEN** 即使 Pub/Sub 消息在 SUBSCRIBE 之前发送，XREAD 也能读到完整 Stream
- **AND** 两者结合保证不丢事件

---

### Requirement: 取消信号

系统 SHALL 通过独立 Pub/Sub 频道 `run:{rid}:cancel` 传递用户取消请求，Worker 订阅后主动停止 eino runner。

#### Scenario: Gateway 发布取消

- **WHEN** 用户调用 `POST /api/runs/{rid}/cancel`
- **THEN** Gateway 调用 `Publisher.PublishCancel(ctx, runID)`
- **AND** 内部 `PUBLISH run:{rid}:cancel "cancel"`
- **AND** 同时 UPDATE `runs.status='cancelled'`（兜底，详见 worker-eino spec）

#### Scenario: Worker 收到取消

- **WHEN** Worker 启动 run 时调用 `Subscriber.SubscribeCancel(ctx, runID)`
- **AND** 收到 cancel 消息
- **THEN** 取消 eino runner 的 ctx
- **AND** Worker 将 run 更新为 cancelled（详见 worker-eino spec §"取消机制"）

#### Scenario: 取消信号丢失时的兜底

- **WHEN** Pub/Sub 消息因网络问题未送达 Worker
- **THEN** Worker 继续执行，eino 完成后 UPDATE `runs.status='success'`
- **AND** 此时 Gateway 已写入 `status='cancelled'`，UPDATE 会冲突
- **AND** Worker SHALL 检测到状态被改为 cancelled 后不覆盖（`UPDATE WHERE status='running'`）

---

### Requirement: 断线重连边界

系统 SHALL 按以下表格定义的边界处理 SSE 断线重连，超过 Stream TTL 时回退到 REST API 获取最终结果。

| 场景 | 行为 |
|------|------|
| 短暂断开（< 1 小时） | Stream 中有完整事件，精确回放 |
| 长时间断开（> 1 小时） | Stream TTL 过期，前端 fallback 调用 REST `GET /api/threads/{tid}/runs/{rid}` 拿最终结果 |
| Gateway Pod 切换 | 新 Gateway 重新 SUBSCRIBE，无影响 |
| Worker 崩溃恢复 | 新 Worker 从 Checkpoint 续跑，可能产生重复事件（按 entry_id 去重，参考 streambridge.Replay 用 lastEventID 自然过滤） |

#### Scenario: Stream 过期前端兜底

- **WHEN** SSE 重连请求的 `Last-Event-ID` 在 Stream 中已不存在
- **THEN** Gateway 返回 HTTP 410 Gone，错误码 `event_log_expired`
- **AND** 前端拿到 410 后调用 REST API `GET /api/threads/{tid}/runs/{rid}` 获取最终结果

---

### Requirement: 降级原则——Redis 挂时不打 DB

系统 SHALL 在 Redis 不可用期间保持降级，**Gateway 不轮询 PG `runs` 表**，避免压力转移。

#### Scenario: Gateway 等待重连

- **WHEN** Redis 不可达
- **THEN** Gateway SSE 连接保持（心跳注释维持）
- **AND** Subscriber 内部指数退避重试（500ms / 1s / 2s / 4s / 8s，max 10 次）
- **AND** Gateway SHALL NOT 查询 `runs` 表轮询状态
- **AND** PG 负载零增长

#### Scenario: Worker 继续执行

- **WHEN** Redis 不可达
- **THEN** Worker eino runner 继续执行（不依赖 Redis）
- **AND** 事件积压在 EventBatcher，Redis 恢复后批量刷入
- **AND** Worker 不停止抢新任务（任务调度通过 PG，不依赖 Redis）

#### Scenario: 用户感知

- **WHEN** Redis 挂掉 15 秒
- **THEN** 前端打字效果"停顿 15 秒"，连接不断
- **AND** Redis 恢复后快速补发积压 token，恢复正常
- **AND** 无错误提示、无白屏

---

### Requirement: 结束标记降级

系统 SHALL 在 Redis 长时间不可用导致 Gateway 收不到 end 事件时，通过查一次 PG 兜底确认 run 是否已结束。

#### Scenario: 心跳超时查询 DB

- **WHEN** Gateway SSE 连接超过 60s 未收到任何事件 且 Redis GET `run:{rid}:status` 失败
- **THEN** Gateway 查询一次 `runs.status` 字段
- **AND** 若 status IN ('success', 'failed', 'cancelled', 'timeout')，发送 SSE end 帧后关闭
- **AND** 此次查询消耗 ~2ms，可忽略

---

### Requirement: 配置项

系统 SHALL 在 `config.yaml` 提供以下可调配置：

```yaml
stream_bridge:
  backend: "redis"                 # 或 "memory"（仅本地开发）
  redis:
    url: "redis://redis-service:6379/0"
  reconnect:
    max_attempts: 10
    base_delay_ms: 500
    max_delay_ms: 8000
  batch:
    window_ms: 20                  # 微批量窗口
    max_buffer: 1000               # 缓冲上限
  stream:
    maxlen: 5000                   # Stream MAXLEN ~
    ttl_seconds: 3600              # Stream EXPIRE
```

#### Scenario: 内存后端用于开发

- **WHEN** `backend: memory`
- **THEN** Publisher 和 Subscriber 通过进程内 channel 通信
- **AND** 仅适用于单进程开发，多 Pod 部署必须用 `redis`

---

### Requirement: 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `streambridge_publish_total` | Counter | event_type | 推送事件次数 |
| `streambridge_publish_latency_seconds` | Histogram | — | XADD + PUBLISH 耗时 |
| `streambridge_subscribe_active` | Gauge | — | 当前活跃订阅数 |
| `streambridge_buffer_size` | Gauge | — | 当前 EventBatcher 缓冲事件数 |
| `streambridge_redis_disconnected_seconds_total` | Counter | — | Redis 不可达累计秒数 |

#### Scenario: Redis 长时间挂触发告警

- **WHEN** `streambridge_redis_disconnected_seconds_total` 在 5 分钟内增长 > 60
- **THEN** 监控告警系统按 P1 告警（详见 `docs/design/14-monitoring-logging.md`）

### Requirement: Publisher 实现细节

系统 SHALL 在 `internal/streambridge` 包实现 `Publisher` 接口，所有 `Publish` 调用经 `EventBatcher` 20ms 窗口聚合后通过 Redis pipeline 批量 XADD + 单次 PUBLISH。

#### Scenario: 20ms 窗口批量

- **WHEN** 20ms 内对同一 runID `Publish` 5 次
- **THEN** EventBatcher 缓冲 5 条
- **AND** 窗口到达时一次 pipeline 包含 5 个 XADD + 1 个 PUBLISH + 1 个 EXPIRE
- **AND** 通过单次 Redis 往返完成

#### Scenario: 缓冲上限丢弃

- **WHEN** 单 run 缓冲超过 1000 条（Redis 不可达期间累积）
- **THEN** EventBatcher FIFO 丢弃最旧事件
- **AND** 写 `slog.Warn("streambridge_buffer_overflow", run_id, dropped_count)`
- **AND** 指标 `streambridge_buffer_size` 持续反映当前数量

#### Scenario: PublishEnd 立即 flush

- **WHEN** Worker 调用 `Publisher.PublishEnd(ctx, runID, endData)`
- **THEN** 立即 flush 该 runID 缓冲中所有事件
- **AND** XADD end 事件（不进入缓冲）
- **AND** PUBLISH `run:{runID}:notify`
- **AND** `SET run:{runID}:status "ended" EX 3600`
- **AND** 清理 EventBatcher 中该 runID 的 bucket

#### Scenario: PublishCancel 不进 Stream

- **WHEN** 调用 `Publisher.PublishCancel(ctx, runID)`
- **THEN** 仅 `PUBLISH run:{runID}:cancel "cancel"`
- **AND** SHALL NOT XADD 任何事件到 stream key
- **AND** SHALL NOT 写 status key

### Requirement: Subscriber 实现细节

系统 SHALL 在 `internal/streambridge` 包实现 `Subscriber` 接口，通过 SUBSCRIBE + non-blocking XREAD 双机制保证不漏事件。

#### Scenario: 启动顺序保证不漏

- **WHEN** `Subscribe(ctx, runID, lastEventID)` 调用
- **THEN** 内部 goroutine 依序：
  1. 先 SUBSCRIBE `run:{runID}:notify`
  2. 再发起 XREAD STREAMS `run:{runID}:stream <lastEventID>` 拉取已有事件
  3. 处理完已有事件后进入 idle 等待 Pub/Sub 唤醒
- **AND** 即使 Pub/Sub 消息在 SUBSCRIBE 之前发送，XREAD 拉取仍能覆盖

#### Scenario: lastEventID 续传

- **WHEN** 重连请求 `Subscribe(ctx, runID, "0-2")`
- **THEN** XREAD 起点为 "0-2"
- **AND** 仅返回 entry_id > "0-2" 的事件

#### Scenario: lastEventID 为空

- **WHEN** `Subscribe(ctx, runID, "")`
- **THEN** XREAD 起点为 "0-0"（最早事件）

#### Scenario: 收到 end 关闭 channel

- **WHEN** Subscriber 从 XREAD 拉到 event_type=end 的事件
- **THEN** 将该事件推 channel
- **AND** UNSUBSCRIBE `run:{runID}:notify`
- **AND** 关闭 channel（不再发送）

#### Scenario: ctx cancel 立即清理

- **WHEN** ctx.Done() 触发
- **THEN** UNSUBSCRIBE + 关闭 channel
- **AND** goroutine 立即退出

### Requirement: SubscribeCancel 实现

系统 SHALL 提供 `Subscriber.SubscribeCancel(ctx, runID)`，Worker 在 run 开始时调用，收到 cancel 消息后向 channel 写一次后关闭。

#### Scenario: cancel 一次性

- **WHEN** Worker `SubscribeCancel` 后收到任意频道消息
- **THEN** 向返回的 channel 写一个 `struct{}{}`
- **AND** UNSUBSCRIBE + 关闭 channel
- **AND** 不接受后续 cancel 消息（已无意义）

#### Scenario: ctx 取消

- **WHEN** Worker run 完成或 ctx 取消
- **THEN** UNSUBSCRIBE + 关闭 channel
- **AND** Worker 不再监听

### Requirement: Redis 重连指数退避

系统 SHALL 在 Subscriber 内部检测到 Redis 不可达时按指数退避重连：500ms, 1s, 2s, 4s, 8s，最大 10 次。

#### Scenario: 重连流程

- **WHEN** Redis 连接错误
- **THEN** Subscriber 关闭当前连接
- **AND** 按 500ms × 2^n（封顶 8000ms）退避重试
- **AND** 重连成功后重新 SUBSCRIBE + XREAD（从最后已知 entry_id 续传）

#### Scenario: 最大重试

- **WHEN** 重试已 10 次仍失败
- **THEN** Subscriber 关闭 channel
- **AND** 写 `slog.Error("streambridge_reconnect_exhausted", run_id)`
- **AND** 调用方（Gateway）感知 channel 关闭后关闭 SSE 连接

#### Scenario: 重连成功不重复事件

- **WHEN** Subscriber 在收到 entry_id "0-5" 后断开
- **AND** 重连成功后从 "0-5" 续传 XREAD
- **THEN** 仅收到 entry_id > "0-5" 的事件
- **AND** "0-5" 自身不重复推送

### Requirement: PG 兜底查询

系统 SHALL 在 SSE 连接持续 60 秒未收到任何事件且 Redis 不可用时，查询一次 PG `runs.status` 字段作为终态兜底。

#### Scenario: 60s 无事件兜底触发

- **WHEN** Subscriber 连续 60 秒未推送事件
- **AND** Redis 当前不可达
- **THEN** 调用 `store.GetRunStatus(runID)`
- **AND** status ∈ {success, failed, cancelled, timeout} → 构造 end 事件推 channel + 关闭

#### Scenario: Redis 健康时不查 PG

- **WHEN** 60s 无事件但 Redis 健康（PING OK）
- **THEN** SHALL NOT 查 PG
- **AND** 继续等待 Pub/Sub 唤醒
- **AND** 写 `slog.Debug("streambridge_no_event_60s", run_id)`（不报警）

#### Scenario: 兜底频率

- **WHEN** PG 查询返回 status=running
- **THEN** 继续等待
- **AND** 下次兜底查询在 60 秒后（不连续轮询）

### Requirement: MemoryBackend 单进程模式

系统 SHALL 提供 `memory` 后端实现，仅供单进程本地开发使用，多副本部署时启动期 WARN 提示。

#### Scenario: 启用 memory 后端

- **WHEN** `config.stream_bridge.backend = "memory"`
- **THEN** Publisher 和 Subscriber 通过进程内 channel 通信
- **AND** 不连接 Redis
- **AND** 单进程内功能正常

#### Scenario: 集群环境警告

- **WHEN** memory 后端被加载
- **AND** 检测到 K8s 环境变量（`KUBERNETES_SERVICE_HOST` 非空）
- **THEN** `slog.Warn("streambridge_memory_in_cluster", "events lost across pods")`
- **AND** 不阻塞启动（避免开发环境意外配置导致崩溃）

### Requirement: SSE 帧序列化工具

系统 SHALL 提供 `FormatSSEFrame(StreamEvent) []byte` 与 `HeartbeatFrame() []byte` 工具函数，封装 SSE 帧格式细节，供 Gateway 调用。

#### Scenario: 标准帧

- **WHEN** 调用 `FormatSSEFrame(StreamEvent{EntryID:"0-3", EventType:"token", Data:[]byte(`{"text":"hi"}`)})`
- **THEN** 返回字符串：
```
id: 0-3
event: token
data: {"text":"hi"}

```
- **AND** 以两个 `\n` 结束

#### Scenario: 多行 data 拆分

- **WHEN** Data 含换行符
- **THEN** 自动按 SSE 规范拆为多个 `data:` 行
- **AND** 浏览器 EventSource 拼接为原始字符串

#### Scenario: 心跳帧

- **WHEN** 调用 `HeartbeatFrame()`
- **THEN** 返回 `": heartbeat\n\n"`（SSE 注释行）

### Requirement: Prometheus 指标

系统 SHALL 暴露以下 Prometheus 指标，所有标签基数受控（无 run_id / agent_id / user_id）：

#### Scenario: 指标清单

- **WHEN** Gateway / Worker 启动且 streambridge 包初始化
- **THEN** 注册以下指标到默认 registry：
  - `streambridge_publish_total{event_type}` (Counter)
  - `streambridge_publish_latency_seconds` (Histogram)
  - `streambridge_subscribe_active` (Gauge)
  - `streambridge_buffer_size` (Gauge)
  - `streambridge_redis_disconnected_seconds_total` (Counter)
- **AND** 标签 `event_type` ∈ {token, thinking, tool_call, tool_result, interrupt, error, end}（基数 ≤ 7）

#### Scenario: Redis 长时间挂触发告警

- **WHEN** `streambridge_redis_disconnected_seconds_total` 5 分钟内增长 > 60
- **THEN** 告警规则（在 Phase 10 monitoring proposal 中定义）按 P1 触发

### Requirement: 配置项与启动校验

系统 SHALL 在 `config.stream_bridge` 段位读取批量窗口 / 缓冲容量 / TTL 等参数，启动期校验合理范围，非法值导致启动失败。

#### Scenario: 默认值

- **WHEN** `config.yaml` 不含 `stream_bridge` 段
- **THEN** 使用默认值：
  - backend: "redis"
  - batch.window_ms: 20
  - batch.max_buffer: 1000
  - stream.maxlen: 5000
  - stream.ttl_seconds: 3600
  - reconnect.max_attempts: 10
  - reconnect.base_delay_ms: 500
  - reconnect.max_delay_ms: 8000

#### Scenario: 非法值拒绝

- **WHEN** `batch.window_ms` 设置为 0 或 > 200
- **THEN** 启动期 `slog.Error` + `os.Exit(2)`

#### Scenario: max_buffer 范围

- **WHEN** `batch.max_buffer` 不在 [10, 10000]
- **THEN** 启动期拒绝

### Requirement: SSE 转发通用 handler

系统 SHALL 在 Gateway 提供 `sse.ServeSSE(c, StreamConfig)` 通用函数，封装订阅 / 心跳 / 关闭 / 410 处理，供外部 stream / 沙盒 / join 三个端点共用。

#### Scenario: 入参契约

- **GIVEN** `StreamConfig` 结构
- **THEN** 包含字段：
  - `Subscriber`: streambridge.Subscriber
  - `RunID`: string
  - `LastEventID`: string（来自 Last-Event-ID header，可空）
  - `HeartbeatGap`: time.Duration（默认 15s）
  - `InitialFrame`: []byte（可选，沙盒/外部需发 pending，join 不发）

#### Scenario: 主循环

- **WHEN** ServeSSE 被调用且鉴权 + writeHeaders 完成
- **THEN** 启动主循环：
  - InitialFrame 非 nil → 写入 + Flush
  - 启动 15s heartbeat ticker
  - select：
    - <-ctx.Done() → UNSUBSCRIBE + return
    - event := <-ch → write FormatSSEFrame(event) + Flush
    - <-ticker.C → write HeartbeatFrame + Flush
    - ch closed（end / 重连失败） → return
- **AND** event_type=end 时写入 end 帧后退出

#### Scenario: lastEventID 过期 410

- **WHEN** Subscribe 返回 `ErrEventLogExpired`
- **THEN** SHALL 在写入 SSE 头之前返回 HTTP 410 + JSON body `{error:"event_log_expired"}`
- **AND** 不升级 SSE

### Requirement: ErrEventLogExpired 接口约定

系统 SHALL 在 `streambridge.Subscriber.Subscribe` 检测到 lastEventID 不在 Stream 范围（已 TTL 过期）时返回明确错误 `ErrEventLogExpired`，调用方据此返回 HTTP 410。

#### Scenario: lastEventID 缺失或为空

- **WHEN** Subscribe lastEventID = ""
- **THEN** 不报 ErrEventLogExpired（从 0-0 起读）

#### Scenario: lastEventID 在范围内

- **WHEN** lastEventID 是 "0-5" 且 Stream 现有 entry "0-3" .. "0-100"
- **THEN** Subscribe 正常返回 channel

#### Scenario: lastEventID 已过期

- **WHEN** lastEventID 是 "0-5" 且 Stream 已 TTL 过期（key 不存在）
- **THEN** Subscribe 返回 `nil, ErrEventLogExpired`
- **AND** 不创建订阅

### Requirement: flushWriter 包装

系统 SHALL 在 SSE handler 内对 `http.ResponseWriter` 包装 `flushWriter`，每次 Write 自动调 `Flush()`，避免 nginx / load balancer 缓冲卡住事件。

#### Scenario: 自动 Flush

- **WHEN** SSE handler 通过 flushWriter Write 任意字节
- **THEN** 内部立即调 `http.Flusher.Flush()`
- **AND** 响应头 `X-Accel-Buffering: no` 已设置

#### Scenario: 不支持 Flusher 的 writer

- **WHEN** ResponseWriter 不实现 http.Flusher
- **THEN** 启动时 panic（开发期暴露错误，生产期不应出现）

### Requirement: 心跳频率与代理超时

系统 SHALL 在 SSE 连接默认每 15 秒发送一次 SSE 注释行心跳，避免 nginx / load balancer 的 60s 默认 idle timeout 断开连接。

#### Scenario: 默认 15 秒

- **WHEN** SSE 连接建立
- **THEN** 每 15s 发送 `: heartbeat\n\n`
- **AND** 客户端 EventSource `onmessage` 不被触发

#### Scenario: 可配置

- **WHEN** `gateway.sse.heartbeat_interval_seconds = 10`
- **THEN** 心跳改为 10s

#### Scenario: 心跳失败立即关闭

- **WHEN** 心跳 Write 失败（客户端已断开）
- **THEN** handler 立即结束循环 + 关闭订阅

### Requirement: admin 与 gateway 同进程 /metrics 端点

系统 SHALL 在 admin（:8080）和 gateway（:8081）两个进程的同 HTTP server 内提供 `/metrics` 路径，由 promhttp 处理，暴露各自侧的指标。

#### Scenario: admin 端点

- **WHEN** admin 启动
- **THEN** `:8080/metrics` 路由注册 `promhttp.HandlerFor(metrics.DefaultRegistry, ...)`
- **AND** 不经过 JWT 中间件
- **AND** 返回 admin 侧指标：
  - http_requests_total{instance="admin", ...}
  - http_request_duration_seconds{instance="admin", ...}
  - streambridge_subscribe_active（sandbox / join SSE 在 admin）
  - agent_quota_*（仅 admin 端 quota CRUD，不含中间件触发）
  - 标准 Go runtime 指标

#### Scenario: gateway 端点

- **WHEN** gateway 启动
- **THEN** `:8081/metrics` 路由注册同上
- **AND** 返回 gateway 侧指标：
  - http_requests_total{instance="gateway", ...}
  - streambridge_subscribe_active（外部 SSE 在 gateway）
  - agent_quota_breach_total / agent_quota_tokens_used / agent_quota_rpm_current（QuotaMiddleware）
  - cancel_received_total / cancel_via_stream_total / cancel_via_heartbeat_total
  - callback_received_total / callback_invalid_total / callback_duplicate_total / inject_run_latency_seconds
  - a2a_tasks_total / a2a_discover_calls_total / a2a_session_active
  - 标准 Go runtime 指标

#### Scenario: 路径不鉴权

- **WHEN** Prometheus / 任意 source 访问任一 /metrics
- **THEN** SHALL NOT 经过 JWT 中间件
- **AND** SHALL NOT 经过 Authenticator
- **AND** 通过 NetworkPolicy 限制访问 source（仅 Prometheus）

#### Scenario: instance label 区分

- **GIVEN** 同名 metric（如 `http_requests_total`）在两个进程都暴露
- **THEN** label `instance` 区分（admin / gateway）
- **AND** Prometheus / Grafana 通过 label 聚合或切片

### Requirement: CronJob Pushgateway 集成

系统 SHALL 在 cronjobs 退出前推送指标到 Pushgateway，避免 Prometheus 错过短任务 scrape 窗口。

#### Scenario: push 入口

- **WHEN** cronjob 任务完成
- **THEN** 调用 `metrics.PushToGateway(ctx, pushgatewayURL, jobName, instance, registry)`
- **AND** jobName = task 名（如 `worker_heartbeat_timeout`）
- **AND** instance = K8s Pod 名或随机 UUID

#### Scenario: push 失败容忍

- **WHEN** Pushgateway 不可达
- **THEN** `slog.Warn("pushgateway_push_failed", err)`
- **AND** 不影响任务退出码（任务本身成功 → exit 0）

#### Scenario: 配置

- **WHEN** `config.metrics.pushgateway_url` 留空
- **THEN** Cronjob 不 push（开发期 / 简化部署）
- **AND** Prometheus 抓取窗口仍可能采集到（任务跑数十秒时）

