# D6. Redis StreamBridge 与 SSE 实时推送

## 6.1 问题定义

pheromoneai 采用跨进程架构，Worker 和 Gateway 分离部署，Worker 和 SSE 消费者在同一个进程中：

```
```

Worker 和 Gateway 在不同 Pod 中，需要跨进程传输事件：

```
Worker Pod ───?─── Gateway Pod ──SSE──► 前端
                        │
                        │
                   跨进程传输？
```

**核心挑战：如何在跨进程的前提下保持打字机效果？**

## 6.2 方案对比

| 方案 | 延迟 | 断线重连 | 引入新组件 | 打字机效果 |
|------|------|:--:|:--:|:--:|
| 数据库轮询 (200ms 间隔) | 0~200ms | ❌ 困难 | 无 | ❌ 卡顿 |
| PostgreSQL NOTIFY/LISTEN | ~5ms | ❌ 需自建 | 无 | ✅ 流畅 |
| **Redis Stream + Pub/Sub** | **~1ms** | **✅ Stream 原生支持** | Redis | **✅ 最流畅** |
| NATS / RabbitMQ | ~1ms | ✅ | 额外组件 | ✅ 流畅 |

**选择 Redis** 的原因：
1. 延迟最低（<2ms 同机房）
2. Stream 数据结构原生支持按 ID 回放（断线重连）
3. 运维成熟度高，大部分团队已有 Redis 运维经验
4. 相比 NATS/RabbitMQ，不引入全新组件类型

## 6.3 Redis 数据结构设计

```
Redis Key 布局:
═══════════════════════════════════════════════════════════════

1. 事件流 (Redis Stream)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:    run:{run_id}:stream                             │
   │ 类型:   Redis Stream                                    │
   │ 写入:   XADD run:{run_id}:stream *                      │
   │         event "token"                                   │
   │         data_json '{"token":"你好","index":15}'          │
   │ 读取:   XREAD BLOCK 5000 STREAMS                        │
   │         run:{run_id}:stream {last_id}                   │
   │ 回放:   XREAD STREAMS run:{run_id}:stream 0-0           │
   │ MAXLEN: ~5000 (约 50KB/run，内存开销极低)                │
   │ TTL:    1 小时 (EXPIRE)                                  │
   │                                                        │
   │ 作用:   事件持久化 + 断线重连回放                         │
   └─────────────────────────────────────────────────────────┘

2. 实时通知 (Redis Pub/Sub)
   ┌─────────────────────────────────────────────────────────┐
   │ Channel: run:{run_id}:notify                            │
   │ 类型:    Redis Pub/Sub                                  │
   │ 发布:    PUBLISH run:{run_id}:notify {latest_entry_id}   │
   │ 订阅:    SUBSCRIBE run:{run_id}:notify                  │
   │                                                        │
   │ 作用:   实时唤醒 Gateway，告知有新事件到达                 │
   │ 注意:   只传 entry_id 作为信号，不传事件数据              │
   │         (Pub/Sub 消息不持久化，数据通过 Stream 获取)       │
   └─────────────────────────────────────────────────────────┘

3. 状态标记 (String)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:    run:{run_id}:status                             │
   │ 类型:   String                                          │
   │ 写入:   SET run:{run_id}:status "ended"                 │
   │ 读取:   GET run:{run_id}:status                         │
   │ TTL:    1 小时                                           │
   │                                                        │
   │ 作用:   快速判断任务是否已结束（避免查 DB）                │
   └─────────────────────────────────────────────────────────┘

4. 取消通知 (Pub/Sub)
   ┌─────────────────────────────────────────────────────────┐
   │ Channel: run:{run_id}:cancel                            │
   │ 类型:   Redis Pub/Sub                                    │
   │ 发布:   PUBLISH run:{run_id}:cancel "cancel"             │
   │        （Gateway cancel API 调用）                        │
   │ 订阅:   SUBSCRIBE run:{run_id}:cancel                    │
   │        （Worker execute_and_release 内订阅）              │
   │                                                        │
   │ 作用:   Gateway 通知 Worker "用户取消了这个任务"            │
   │ 注意:   Pub/Sub 消息不持久化，可能丢失。                  │
   │        丢失不影响正确性——DB 中 status 已改为 interrupted， │
   │        Worker 最终也会从 DB 状态发现任务已取消             │
   └─────────────────────────────────────────────────────────┘
```

### 为什么不用 Redis Stream Consumer Group？

Redis Stream Consumer Group 适合多个消费者**竞争消费同一条消息**的场景（类似 Kafka Consumer Group）。但我们的场景是：

- 每个 `run_id` 只有一个 Worker 生产、一个 Gateway 消费
- 需要支持按 `entry_id` 回放（断线重连）
- Gateway 可能不止一个副本（负载均衡），但每个副本需要独立消费

因此使用**手动 `XADD`/`XREAD` + Pub/Sub 通知**，而非 Consumer Group。架构更简单，延迟更低。

## 6.4 接口职责约定

StreamBridge 是 Worker 和 Gateway 之间的事件管道，分为生产者和消费者两侧。

### 6.4.1 接口定义

**生产者侧（Worker 调用）**：

- `Publish(runID, eventType, data)` — 每产生一个事件（token / tool_result / ...）调用，内部执行 XADD + PUBLISH
- `PublishEnd(runID)` — run 完成后调用，设置 `run:{runID}:status = "ended"` 并发 `__end__` 通知

**消费者侧（Gateway 调用）**：

- `Subscribe(runID, lastEventID) <-chan StreamEvent` — 订阅事件流，支持从 `lastEventID` 回放（断线重连）；lastEventID 为空时从头开始
- `SubscribeCancel(runID) <-chan struct{}` — 监听取消信号（`run:{runID}:cancel` Pub/Sub channel）

**Worker 取消发布（Gateway 调用）**：

- `PublishCancel(runID)` — 用户取消时调用，执行 `XADD run:{runID}:cancel` 通知 Worker

### 6.4.2 事件批量缓冲（Worker 侧）

Worker 不会每个 token 立即写 Redis，而是通过 20ms 微批量窗口合并写入：

- 窗口内的事件积攒后一次性 XADD + PUBLISH
- 降低约 75% 的 Redis 操作量（100 tokens/s → 50 次 XADD/s）
- 首 token 延迟增加最多 20ms（人眼不可感知）
- Redis 不可达时：缓冲事件不丢弃，等待恢复后批量刷入；缓冲上限 1000 条，超限时头截断
- run 完成时：强制 flush（最多等待 30s），超时后放弃剩余事件（最终结果仍在 PG）

### 6.4.3 Gateway SSE 出口约定

Gateway 消费 StreamBridge 事件，转发为 SSE frame：

- 每个 `StreamEvent` 对应一个 SSE 事件帧，格式：`id: {entry_id}\nevent: {type}\ndata: {json}\n\n`
- 每 15s 发送一次 `": heartbeat\n\n"` 注释保持连接存活
- 收到 `__end__` 信号后发送 `event: end\ndata: {}\n\n`，关闭连接
- 支持 `Last-Event-ID` 请求头（浏览器断线重连自动携带），从 Redis Stream 回放丢失事件

### 6.4.4 缓冲效果分析

```
场景: LLM 以 100 tokens/s 输出

无缓冲:
  每秒 100 次 XADD + 100 次 PUBLISH = 200 次 Redis 操作/s/run
  10 个并发 run → 2000 次/s

有缓冲 (20ms 窗口):
  每 20ms flush 一次 → 50 次 flush/s
  每次 flush 包含约 2 个 token（100 tokens/s ÷ 50 flush/s）
  每秒 50 次 XADD + 50 次 PUBLISH = 100 次 Redis 操作/s/run
  10 个并发 run → 500 次/s

  降低 75% 的 Redis 操作量
  首 token 延迟增加: 最多 20ms（完全不可感知）
```

## 6.5 断线重连

### 6.5.1 浏览器自动重连

浏览器 `EventSource` API 在网络断开后会自动重连，并在请求头中携带 `Last-Event-ID`。Gateway 的 StreamBridge 消费者接受 `lastEventID` 参数，通过 Redis Stream 的 `XREAD` 回放丢失的事件。

```
连接断开过程:
═══════════════════════════════════════════════════════════

  前端                       Gateway                       Redis
  ────                       ───────                       ─────

  收到 event id="abc-1"  ◄─── yield id="abc-1"  ◄─── Stream entry "abc-1"
  收到 event id="abc-2"  ◄─── yield id="abc-2"  ◄─── Stream entry "abc-2"
  
  ═══ 网络断开 (WiFi 切换 / 移动网络) ═══

  EventSource 自动重连
  请求头: Last-Event-ID: abc-2
  ───────────────────────►
                            subscribe(run_id,
                              last_event_id="abc-2")
                            ──────────────────────►
                                                      XREAD {stream: "abc-2"}
                                                      ← entry "abc-3" ...
                                                      ← entry "abc-4" ...
                            ◄──────────────────────
                            yield id="abc-3"
                            yield id="abc-4"
  ◄─── 补发 abc-3, abc-4
  ◄─── 继续实时事件...
```

### 6.5.2 回放边界

| 场景 | 行为 |
|------|------|
| 短暂断开（< 1 小时） | Redis Stream 中有完整事件，精确回放 |
| 长时间断开（> 1 小时） | Stream 已 TTL 过期，无法回放。前端应重新发起请求或显示错误提示 |
| Gateway Pod 切换 | 新 Gateway 订阅 Redis，无影响 |
| Worker 崩溃恢复 | 新 Worker 从 Checkpoint 继续，产生新事件，Gateway 正常接收 |

## 6.6 延迟分析

```
逐 Token 完整链路 (同机房部署):
═══════════════════════════════════════════════════════════

Worker Pod                         Redis                  Gateway Pod        前端
─────────                          ─────                  ───────────        ────

LLM 输出 token "你好"
  │
  ├─ 0.1ms  json.dumps
  ├─ 0.2ms  XADD stream
  │             │
  │             ├─ 0.1ms  写内存
  │             │
  ├─ 0.1ms  PUBLISH notify
  │             │
  │             ├─ 0.1ms  路由消息
  │             │
  │             │        0.5ms (同机房网络延迟)
  │             │
  │             └────────────────────► 收到 Pub/Sub 消息
  │                                    │
  │                                    ├─ 0.2ms  XREAD stream
  │                                    │         ← entry_id="xyz"
  │                                    │
  │                                    ├─ 0.1ms  json.loads
  │                                    ├─ 0.1ms  yield StreamEvent
  │                                    │
  │                                    ├─ 0.1ms  构建 SSE frame
  │                                    │
  │                                    └─────────► EventSource
  │                                                ├─ 渲染 "你好"
  │
  ── 累计延迟: ~1.5ms ──

对比:
  人眼感知阈值: ~50ms
  单字阅读时间: ~200-300ms
  进程内延迟:  <0.1ms

  结论: 1.5ms vs 0.1ms 的差异人眼完全不可感知，打字机效果完美保留
```

## 6.7 配置

```yaml
# config.yaml — stream_bridge 配置

stream_bridge:
  backend: "redis"
  redis:
    url: "redis://redis-service:6379/0"
    # 生产环境可以是 Redis Cluster 或 Sentinel 代理的 VIP，
    # 对应用层完全透明——主从切换、分片由运维侧处理，
    # 应用只需要这一个 URL

  # 重连配置
  reconnect:
    max_attempts: 10           # 最大重连次数
    base_delay_ms: 500         # 初始退避 0.5s
    max_delay_ms: 8000         # 最大退避 8s

  # 本地开发环境: 使用内存 Stream Bridge（仅限单进程开发环境）
  # backend: "memory"

## 6.8 Redis 高可用（运维层）

应用只连一个 `redis://redis-service:6379/0`，高可用由运维侧保证：

```
线上部署:                              应用视角:
                                      
  Redis Cluster / Sentinel             redis://redis-service:6379/0
  ┌──────┐ ┌──────┐ ┌──────┐          ┌─────────────────────┐
  │Master│ │Master│ │Master│          │ 一个 URL             │
  │  +   │ │  +   │ │  +   │    →     │ 主从切换 对应用透明   │
  │Repl  │ │Repl  │ │Repl  │          │ 分片    对应用透明   │
  └──────┘ └──────┘ └──────┘          └─────────────────────┘

  主从切换期间 5~15 秒不可用 → 应用层走降级路径（见 4.9）
  切换完成后连接自动恢复 → 订阅自动重建 → 事件回放
```

## 6.9 降级设计

### 6.9.1 核心原则

**Redis 是加速层，PG 是数据源。降级期间宁愿让用户等，也不能把压力转移到 PG。**

降级的代价是**短暂卡顿**，不是数据丢失或 DB 被打垮。

### 6.9.2 用户看到什么

```
正常时:                              Redis 挂了的 15 秒内:
                                   
  🤖 改写结果如下：                   🤖 改写结果如下：
  1. 标题优化——将原标题...            1. 标题优化——将原标题...
  2. 段落重组——建议将第二段...        2. 段落重组——建议将第二段...
  3. 引言扩写——原引言过于简...        3. 引言扩写——原引言过于简...
                                     ← 停在这里，不再动了
                                     ← SSE 连接未断（心跳注释保持）
                                     
                                    Redis 恢复后:
                                    
                                    ...扩充背景信息，增加数据支撑。
                                    4. 结尾优化——修改结尾的CTA...
                                    ← 快速补发积压的 token，恢复正常

用户感知: 打了十几秒的嗝，然后加速吐出积压内容，没有白屏，没有报错。
```

### 6.9.3 关键：降级不打 DB

**Gateway 降级期间不对 DB 做任何查询。**

```
Gateway 的 SSE 出口:

  while 重试连接中:
    await context.sleep(backoff)     ← 只睡觉，不查 DB
    # 不轮询 runs 表
    # 不查任务状态
    # 就干等 Redis 恢复

  SSE 连接: 心跳注释保持存活
  前端:     EventSource 不超时，不重连

结果: Redis 挂了期间，PG 负载为零增长 ✅
```

**Worker 降级期间也不额外查 DB。** eino 继续执行（不依赖 Redis），事件缓冲在 EventBatcher 里，等 Redis 恢复后刷入。任务本身的执行不受影响。

### 6.9.4 各降级路径汇总

```
路径               触发条件           行为                  用户感知         DB 影响
──────────────────────────────────────────────────────────────────────────────
SSE 事件中断       Redis 不可达       Worker 缓冲事件         打字停顿          零
                                      Gateway 等待重连       连接保持

取消信号丢失       Pub/Sub 断连       当没取消，继续执行        取消延迟          零
                                      DB 状态最终兜底         (下次查DB发现)

结束标记丢失       Redis GET 失败     Gateway 查 DB runs 表   无感知            多1次查询
                                                          (正常关闭SSE)     (~2ms，可忽略)

事件缓冲溢出       Redis 长时间挂     丢弃最旧的事件           可能丢中间token   零
                  (>10s)            最终结果仍在 DB          历史API可补全

Redis 完全恢复     TCP 重连成功       Worker 批量刷缓冲       快速补发积压内容   零
                                      Gateway 从last_event   恢复正常
                                      _id 回放 Stream
```

### 6.9.5 前端如何补全

如果 Redis 长时间不可用导致 SSE 事件流不完整，前端有两个兜底：

```
① SSE 连接正常关闭（收到 event: end）
   → 前端正常渲染，可能缺少中间 token（极罕见，需 Redis 挂 10s+ 且 buffer 满）

② 用户刷新页面 / 重新进入
   → 调用 GET /api/threads/{id}/runs/{rid}
   → 返回 DB 中存储的最后一条 AI 消息（完整文本）
   → 前端用完整文本替换 SSE 流式片段

③ 历史 API
   → GET /api/threads/{id}/runs?limit=10
   → 返回完整的消息历史
```

**最终数据永远在 PG，前端总能通过 REST API 拿到完整结果。** SSE 只是让用户看到过程，不是唯一数据源。

---

## 6.10 实现级数据流时序（add-streambridge-redis 落地）

本节对应 `internal/streambridge` 包的真实命令流。Redis 键约定：

| 键 | 类型 | 用途 |
|----|------|------|
| `run:{runID}:stream` | Stream | XADD 目标，`MAXLEN ~ 5000` + `EXPIRE 1h` |
| `run:{runID}:notify` | Pub/Sub | 唤醒频道，每次 flush 一条 PUBLISH |
| `run:{runID}:cancel` | Pub/Sub | 取消信号，不进 Stream |
| `run:{runID}:status` | String | `PublishEnd` 写 `ended` EX 3600 |

### 6.10.1 正常推送时序

```
Worker (Publisher)                Redis                      Gateway (Subscriber)          前端 SSE
    │                                │                              │                          │
    │ Publish(token,t1)              │                              │                          │
    │─Add→EventBatcher 缓冲─────────▶│                              │                          │
    │ Publish(token,t2)              │                              │                          │
    │─Add→缓冲(2 条)────────────────▶│                              │                          │
    │                                │                              │                          │
    │  [20ms 窗口到]                 │                              │                          │
    │  pipeline:                     │                              │                          │
    │    XADD stream * type=token..  │                              │                          │
    │    XADD stream * type=token..  │                              │                          │
    │    PUBLISH notify "events"     │                              │                          │
    │    EXPIRE stream 3600──────────▶│                             │                          │
    │                                │──PUBLISH notify 投递────────▶│                          │
    │                                │                              │ [notify 唤醒]            │
    │                                │◀──XREAD stream <lastID>──────│                          │
    │                                │──返回 2 条 entry─────────────▶│                         │
    │                                │                              │──FormatSSEFrame→data:──▶│
    │ PublishEnd(endData)            │                              │                          │
    │  FlushRun(立即) + pipeline:    │                              │                          │
    │    XADD stream * type=end..    │                              │                          │
    │    PUBLISH notify "end"        │                              │                          │
    │    SET status "ended" EX 3600──▶│                             │                          │
    │    EXPIRE stream 3600──────────▶│                             │                          │
    │                                │──PUBLISH notify 投递────────▶│                          │
    │                                │◀──XREAD stream <lastID>──────│                          │
    │                                │──返回 1 条 end───────────────▶│                         │
    │                                │                              │ [收到 end]               │
    │                                │                              │  UNSUBSCRIBE notify      │
    │                                │                              │  close(channel)─────────▶│ [SSE 关闭]
```

### 6.10.2 双重唤醒不漏事件（SUBSCRIBE-before-XREAD）

```
Worker 在 Gateway SUBSCRIBE 之前就 XADD 了一条事件
    │
    │  XADD stream * type=token ────▶ Redis (entry 已落 stream)
    │  PUBLISH notify "events" ─────▶ Redis (Gateway 还没订阅，丢失)
    │
    │                          Gateway Subscribe(runID, "0-0")
    │                            1. SUBSCRIBE notify ──────────▶ Redis (订阅生效)
    │                            2. XREAD stream "0-0" ────────▶ Redis
    │                               ◀──返回那条已存在的事件───  (覆盖了丢失的 PUBLISH)
    │                            3. 进入 idle 等 notify
```

`SUBSCRIBE` 在 `XREAD` 之前 + `XREAD` 起点用 `lastEventID`，保证即使 PUBLISH 抢在 SUBSCRIBE 之前发出，XREAD 也能把已落 stream 的事件拉回来。

### 6.10.3 PG 兜底（Redis 挂时）

```
Gateway Subscriber 内 ticker 每 60s：
    │
    │  [60s 无事件]
    │  redisHealthy? PING ──▶ 失败 (Redis 不可达)
    │  store.GetRunStatus(runID) ──▶ PG
    │     status = "success" ∈ {success,failed,cancelled,timeout}
    │  → 构造 synthetic end 事件推 channel
    │  → close(channel)，SSE 连接关闭
```

Redis 健康时不查 PG（spec 强约束），仅 `slog.Debug("streambridge_no_event_60s")`。
