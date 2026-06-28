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
