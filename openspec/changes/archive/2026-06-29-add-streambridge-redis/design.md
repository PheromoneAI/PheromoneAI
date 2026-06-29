# Design Decisions

## EventBatcher 粒度

| 粒度 | 取舍 |
|------|------|
| 全局单 batcher | 简单，但跨 run 互相阻塞 |
| 每 run 独立 batcher | 隔离，但 goroutine 数 = 活跃 run 数 |

**采纳**：每 runID 独立缓冲（map[runID] *bucket），结束后清理。每 run goroutine 数限制在合理范围（Worker 单进程并发 50-100 run）。

## flush 触发条件

| 条件 | 行为 |
|------|------|
| 20ms 时间窗口到 | 触发 flush |
| 缓冲达 100 条 | 立即 flush（避免单次 batch 太大） |
| PublishEnd 调用 | 立即 flush + 写 end |
| ctx cancel | 立即 flush 剩余 + 退出 |

100 条上限既保证单次 pipeline 不过大（~50KB），又允许首 token 快速可见。

## XADD MAXLEN 选择

`MAXLEN ~ 5000` （非精确模式，允许稍微多）：

- 精确 MAXLEN 会强制 trim，性能差
- `~` 模式 Redis 内部按节点 trim，更快
- 5000 条按平均事件大小 100 字节 = 500KB/run，可接受

## TTL 续期策略

每次 XADD 都执行 EXPIRE：

- Stream 不在使用时不续期 → 1 小时自动过期 → 内存回收
- 持续推送的 run TTL 一直续到结束 + 1 小时

不用 `EXPIREAT NOW + 1h` 因为 EXPIRE 在 redis-go 中更简单且原子。

## 不使用 Consumer Group

spec 已明确：每个 Gateway 副本独立 XREAD。原因：

- Gateway 是无状态扁平，无需 worker affinity
- Consumer Group 处理 ACK / pending entries 复杂，无对应收益
- 多 Gateway 副本同时订阅是 fan-out 模式（同一事件多副本都收），与负载均衡刚好契合

## Pub/Sub 唤醒 vs XREAD BLOCK

| 方案 | 取舍 |
|------|------|
| XREAD BLOCK | 单连接长轮询，多 run 多连接 |
| Pub/Sub 唤醒 + XREAD non-blocking | 一个 SUBSCRIBE 多 run（channel pattern） |

**采纳**：每 run 独立 SUBSCRIBE 频道（不用 pattern subscribe 因为有性能开销）。

每个 Subscriber 实例（对应一个 SSE 连接）：1 SUBSCRIBE + N 个 XREAD（按需）。Redis 连接池复用。

## Pub/Sub 漏消息保护

理论场景：Worker XADD 后立即 PUBLISH，但 Gateway SUBSCRIBE 在 PUBLISH 之后到达 → 漏一次唤醒。

防御：Subscriber 启动时先 SUBSCRIBE 再 XREAD（从 lastEventID 起读），如果 XREAD 当时已有事件，立即处理 → 不漏。

进入 idle 等待时若 Pub/Sub 漏发 → 后续 XADD 会再 PUBLISH，下次唤醒。最差情况：等到第二个事件出现才被唤醒（少见，且通常事件密集）。

## 指数退避参数

```
500ms, 1s, 2s, 4s, 8s × 10次 = 总尝试 ~ 31s
```

10 次后停止 → channel close + 上游决定（Gateway 关闭 SSE 连接）。

可调（`stream_bridge.reconnect.max_attempts`）。

## PG 兜底的边界

spec 明确「Redis 挂时不打 DB 轮询」，但允许「60s 无事件后查一次 PG」作为兜底。本 proposal 实现：

```go
ticker := time.NewTicker(60 * time.Second)
for {
    select {
    case <-eventCh:
        ticker.Reset(60 * time.Second)
    case <-ticker.C:
        if redisHealthy { continue }       // Redis 活就不查
        status := pg.GetRunStatus(runID)
        if isTerminal(status) {
            emit end event
            close ch
        }
    }
}
```

每个 SSE 连接 60s 一次 PG 查询 = QPS 极低，可接受。

## MemoryBackend 用途

`backend: memory` 仅本地开发：

- 单进程跑 Gateway + Worker（make dev）
- 避免起 Redis docker
- 演示与教学

生产强制 `redis`。启动期 WARN 若 memory + 多副本检测：

```go
if cfg.Backend == "memory" && os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
    slog.Warn("streambridge memory backend in cluster — events lost across pods")
}
```

## SSE 帧规范

spec 已说明帧格式。SSE data 字段不允许换行（按行解析），所以多行 JSON 需拆：

```
data: line1
data: line2
```

浏览器 EventSource 拼接为 `line1\nline2`。本 proposal 工具函数自动处理换行 split。

## 指标基数控制

| 指标 | label | 基数 |
|------|-------|------|
| publish_total | event_type | ~7 (token/thinking/...) |
| publish_latency_seconds | — | 0 |
| subscribe_active | — | 0 |
| buffer_size | — | 0 |
| redis_disconnected_seconds_total | — | 0 |

无 `run_id` / `agent_id` / `team_id` 标签（高基数会爆 Prometheus）。需细分时用 Loki 日志按字段查询。

## 内存评估

| 组件 | 单 run | 100 并发 run |
|------|--------|-------------|
| Worker 缓冲 1000 条 × 平均 200 字节 | ~200KB | ~20MB |
| Redis Stream MAXLEN 5000 × 100 字节 | ~500KB | ~50MB |
| Subscriber 内部 channel buffer | ~100KB | ~10MB |

Worker 内存预算 200MB，Gateway 200MB，Redis 1GB 足够 100+ 并发 run。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| redis-stream-go SDK | go-redis/v9 已支持 XADD / XREAD / SUBSCRIBE |
| NATS / Kafka | v0.2 评估 |
| WebSocket 替代 SSE | 浏览器原生 EventSource 已够 |
| Centrifugo / Soketi | 自建轻量栈足够 |
