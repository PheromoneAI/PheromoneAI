# Spec Delta: redis-streambridge

## ADDED Requirements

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
