# Design Decisions

## SSE handler 通用化

三个端点（外部 stream / 沙盒 / join）都做"订阅 Redis → 转 SSE"，抽取为通用 `sse.ServeSSE(c, cfg)`：

- 业务 handler 仅做"鉴权 + 写 runs"
- 通用 handler 处理"订阅 + 心跳 + 关闭 + 410"

避免三份相似代码漂移。

## RunStream 占位 → 真实的替换

URL / Headers / 响应体结构稳定（spec 已约定）：

| 字段 | 占位 | 真实 |
|------|------|------|
| `event: pending` | 立即发 | 立即发 |
| `event: token/thinking/...` | 不发 | 实时转发 |
| `event: end` | 30s 后 timeout | run 结束时 end |
| `event: timeout` | 占位发 | 不发（用 end 终结） |

客户端无须改逻辑（占位时期已能解析 pending；真实时期 token 在 pending 之后正常解析）。

## wait 端点的实时唤醒

占位用 1s 轮询；真实改为 Subscriber：

```go
ch, _ := sub.Subscribe(ctx, runID, "")
deadline := time.NewTimer(5 * time.Minute)
for {
    select {
    case ev := <-ch:
        if ev.EventType == "end" {
            // 解析 endData 得 status / output
            return resp
        }
    case <-deadline.C:
        return 504
    case <-ctx.Done():
        return ctxErr
    }
}
```

延迟从 ~500ms 平均（轮询 1s/2）降到 ~20ms（微批量窗口）。

## 沙盒 thread_id 强制前缀

| 选择 | 取舍 |
|------|------|
| 强制 `sandbox-` 前缀 | 严格隔离，错误时立刻可见 |
| 仅 metadata 标记，thread_id 任意 | 灵活，但易误用 |

**采纳**：强制前缀。用户传 thread_id 但不带前缀 → 400。

理由：

- 安全：沙盒不应能写入生产 thread（污染记忆 / 计费）
- 可观测：`sandbox-` 前缀让 SQL / Loki 查询自然分桶

自动生成场景：`sandbox-{agent_id}-{user_id}-{nanoid(8)}`，每次新建（不复用），避免沙盒间相互污染。

## sandbox metadata 字段

```json
{
  "source": "sandbox",
  "sandbox": true,
  "operator_user_id": "u_xxx",
  "client_ip": "...",
  "client_ua": "..."
}
```

`sandbox: true` 冗余于 `source: "sandbox"`，但 Worker / Quota 检查时直接读 `sandbox` 字段更简单（不用解析 source 字符串）。

## join 端点的权限

`GET /api/threads/{tid}/runs/{rid}/join`：

- 由 run_id 反查 agent_id
- 用 RequireAgentRole("admin","write","read")
- 用户对该 Agent 有读权限即可看历史输出

不实现按 thread 维度的细粒度 ACL（v0.1 thread 是 Agent 内部细节）。

## flushWriter 必要性

nginx / cloud load balancer 默认缓冲响应。SSE 必须：

1. 响应头 `X-Accel-Buffering: no`（告知 nginx 不缓冲）
2. 每写一条事件后显式调用 `http.Flusher.Flush()`

gin 的 `c.SSEvent()` 自动 flush，但我们不用 SSEvent（要自定义 event/id 字段），所以 wrap helper。

## 心跳频率

| 频率 | 取舍 |
|------|------|
| 5s | 流量大 |
| 15s | 平衡 |
| 30s | 部分代理 30s 超时 |

**采纳**：15s。常见 nginx default proxy_read_timeout = 60s，15s 心跳给足两次失败重试余量。

## 410 vs 不发任何东西

| 方案 | 取舍 |
|------|------|
| Stream TTL 超时 → 不响应 | 客户端 hang |
| 升级 SSE 前发 410 | 客户端可立即 fallback REST |

**采纳**：升级 SSE 前先调 `sub.Subscribe(ctx, runID, lastEventID)`，如果 Subscriber 立即返回 `ErrEventLogExpired`（实现层在 XREAD 时检查 lastEventID 是否在 Stream 范围内），handler 返回 410 标准 JSON。

升级后 SSE 帧期间出问题：发 error 事件然后关闭（不能改 status code）。

## CORS

外部 API（`/api/v1/*`）需要跨域：

- 配置 `allowed_origins` 白名单
- 仅 EventSource 默认行为（GET，无 cookie，不带 preflight）
- 跨域请求体 = JSON post，浏览器会做 preflight；外部 SSE 客户端通常不在浏览器

内部端点（`/api/*`）同源（Web 同域部署）：

- CORS 仅本地开发跨端口时需要
- 生产域名相同则跳过

## 重试场景

| 场景 | 行为 |
|------|------|
| EventSource 自动重连 | 用 lastEventID 续传 |
| Stream 过期 | 410 → 客户端 fallback REST `GET /runs/{rid}` |
| Subscriber 连不上 Redis | 持续重连（Stream内部已重试）|
| Gateway Pod 切换 | EventSource 自动重连到新 Pod，续传 |

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| go-sse / r3labs/sse | 自实现简单，避免新依赖 |
| ginCORS | 已用 add-bootstrap-http-server 的 CORS |
| WebSocket library | SSE 满足需求 |
