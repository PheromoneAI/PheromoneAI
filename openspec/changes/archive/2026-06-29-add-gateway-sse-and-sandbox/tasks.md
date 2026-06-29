# Tasks

## 1. 通用 SSE 转发 handler

- [x] 1.1 `internal/gateway/sse/handler.go`：
```go
type StreamConfig struct {
    Subscriber   streambridge.Subscriber
    RunID        string
    LastEventID  string  // 来自请求头
    HeartbeatGap time.Duration  // 默认 15s
    InitialFrame []byte  // 可选首帧（pending event）
}

func ServeSSE(c *gin.Context, cfg StreamConfig) error
```
- [x] 1.2 ServeSSE 流程：
  - 设置 SSE 响应头
  - flushWriter 包装 c.Writer
  - 发送 InitialFrame（若有）
  - 调 sub.Subscribe(ctx, runID, lastEventID) 拿 channel
  - 启动 heartbeat ticker（15s）
  - 主循环 select：
    - <-ctx.Done() → 关闭
    - event := <-ch → write FormatSSEFrame(event) + flush
    - <-heartbeatTicker.C → write HeartbeatFrame + flush
    - channel closed → 退出循环
  - 处理 channel 关闭信号（end / 重连失败）
- [x] 1.3 lastEventID 超期：
  - Subscribe 返回错误 `streambridge.ErrEventLogExpired`
  - handler 返回 410 `event_log_expired`

## 2. RunStream 真实实现

- [x] 2.1 重写 `external_api_handler.go` 的 `RunStream`：
  - 校验 + 写 runs（同占位实现）
  - 取 `Last-Event-ID` 请求头
  - 调 `sse.ServeSSE` 配置 InitialFrame = pending 事件 + 该 runID 订阅
- [x] 2.2 与占位实现 URL / 状态码 / 响应头一致（已稳定）

## 3. RunWait 真实实现

- [x] 3.1 重写 `RunWait`：
  - 写 runs
  - 调 `sub.Subscribe(ctx, runID, "")` 拿 channel
  - 监听事件，遇到 `end` 事件提取 endData 中 status → 返回 200
  - 5 分钟超时（context.WithDeadline）→ 504
  - 注意：wait 不写 SSE，但仍订阅 Stream 以便实时唤醒
  - 关闭订阅
- [x] 3.2 性能：相比占位的 1s 轮询，wait 用 Subscriber 实时唤醒（< 100ms 延迟）

## 4. 沙盒端点

- [x] 4.1 `internal/gateway/handler/sandbox_handler.go`：
- [x] 4.2 `POST /api/agents/{name}/sandbox/runs/stream`：
  - 中间件：登录 + `RequireAgentRole("admin","write")`
  - body 同外部 RunStream
  - thread_id：
    - 用户传入则 `sandbox-` 前缀强制；不带前缀的拒绝 400 `sandbox_thread_id_invalid`
    - 未传入则 `sandbox-{agent_id}-{user_id}-{nanoid(8)}`
  - metadata_json：`{source: "sandbox", sandbox: true, operator_user_id, client_ip, client_ua}`
  - 跳过 Agent.status == published 校验（draft / disabled 都可）
  - 调 sse.ServeSSE

## 5. 内部 join 端点

- [x] 5.1 `GET /api/threads/{tid}/runs/{rid}/join`：
  - 中间件：登录
  - 由 run_id 反查 agent_id（GetRunByID）→ 再 RBAC RequireAgentRole("admin","write","read")
  - 取 `Last-Event-ID` 请求头
  - 调 sse.ServeSSE（不带 InitialFrame）
- [x] 5.2 用途：
  - 用户刷新页面恢复 thread 状态
  - 多设备同步看 Agent 输出

## 6. 心跳保活

- [x] 6.1 SSE 连接每 15s 发送一次 `: heartbeat\n\n`（SSE 注释行）
- [x] 6.2 让 nginx / load balancer 不超时断开
- [x] 6.3 客户端 EventSource 无感知（注释行不触发 onmessage）

## 7. 错误响应

- [x] 7.1 SSE 流期间错误：
  - 已升级为 SSE 后无法回 JSON 错误响应
  - 改为发 `event: error\ndata: {error: "...", trace_id: "..."}\n\n` 后关闭
- [x] 7.2 SSE 升级前错误（如认证失败）：
  - 返回标准 JSON `{error, message, trace_id}`
- [x] 7.3 410 Gone：
  - 升级 SSE 前，Subscriber 报 EventLogExpired → 返回标准 JSON 410

## 8. flushWriter

- [x] 8.1 SSE 必须显式 flush 每条事件，否则 nginx 缓冲会卡住
- [x] 8.2 gin 的 c.Writer 支持 `http.Flusher`，wrap 一层 helper：
```go
type flushWriter struct {
    w http.ResponseWriter
    f http.Flusher
}
func (fw *flushWriter) Write(p []byte) (int, error) {
    n, err := fw.w.Write(p)
    fw.f.Flush()
    return n, err
}
```

## 9. CORS 与跨域

- [x] 9.1 SSE 端点支持跨域：
  - 响应头 `Access-Control-Allow-Origin` 按 config 配置
  - SSE 不能用 preflight（GET only），但 EventSource 默认 CORS 模式不发 cookie
- [x] 9.2 沙盒端点是同源（Web 同域）通常不需特殊处理

## 10. 配置

- [x] 10.1 `gateway:`
```yaml
gateway:
  sse:
    heartbeat_interval_seconds: 15
    wait_timeout_seconds: 300
  cors:
    allowed_origins: ["https://app.example.com"]
```

## 11. 测试

- [x] 11.1 `sse_handler_test.go`：
  - 写入事件 → 收到 SSE 帧（正确格式）
  - 15s 后心跳出现
  - ctx 取消立即关闭
- [x] 11.2 `external_api_run_stream_test.go`：
  - 完整流程：mock Publisher → SSE 客户端收到 pending → token × N → end
- [x] 11.3 `sandbox_handler_test.go`：
  - thread_id 自动生成 sandbox- 前缀
  - draft Agent 沙盒可调
  - 外部 RunStream 对 draft Agent 返回 403
- [x] 11.4 `join_handler_test.go`：
  - 已结束 run join → 立即收到 end 帧
  - 进行中 run join → 持续收到事件

## 12. 集成测试

- [x] 12.1 testcontainers PG + Redis + 启动 Worker：
  - 完整端到端：沙盒发起 → Worker 抢 → mock LLM → SSE 收到 token → end
  - 测 Last-Event-ID 重连续传
  - 测 410 行为（Stream 超时）

## 13. 文档

- [x] 13.1 docs/api/sse.md：SSE 客户端示例（JS EventSource + Python httpx-sse + curl）
- [x] 13.2 docs/development.md：沙盒调试指南

---

## 落地偏差说明（以现有代码 + 0005 schema 为准，同 phase5/6 惯例）

1. **handler 落 `internal/agent/externalapi/handler`**（非 proposal 写的 `internal/gateway/handler`/`internal/gateway/sse` 单独包）——同 phase5 惯例，项目模式 `internal/{domain}/handler`。`internal/gateway/sse` 是新建的通用 SSE 转发包（`ServeSSE`），沙盒/join/外部 stream 三端点共用；业务 handler（含 RunStream/RunWait/sandbox/join）落 externalapi/handler。
2. **`ErrEventLogExpired` 是本 change 新增 sentinel**——streambridge 现有 errors.go 只有 `ErrReconnectExhausted`。在 `Subscribe` 中检测：非空 lastEventID + Stream key 不存在（`EXISTS` 返回 0）→ 返回 `nil, ErrEventLogExpired`（同步、不创建订阅）。memory backend 同步：非空 lastEventID + 该 runID 从未发布 → 过期。
3. **thread_id 用 `RandomBase62(8)` 非 nanoid**——项目惯例用 `crypto.RandomBase62`（phase4/5），spec 写 nanoid 是笔误。格式 `sandbox-{agent_id}-{user_id}-{RandomBase62(8)}`。
4. **`gateway.cors` 复用 `http.gateway.cors`**——已有 `HTTPInstanceConfig.CORS`，不重复造 `gateway.cors` 段。spec task 10.1 的 `gateway.cors` 描述是示意，实际 CORS 走 http.gateway.cors。
5. **`run.Store` 加 `GetRunAgentID`**（不 scoped）——join 反查 agent_id 需要。sqlc 加 `GetRunAgentID` 查询。
6. **join RBAC 内联**（非 RequireAgentRole 中间件）——agent_id 运行时从 run 反查，不在 URL，中间件无法用。handler 内复制决策树：平台admin 短路 → team owner 短路 → agent role ∈ {admin,write,read}。
7. **RunWait 不写 SSE**——订阅 Stream 仅监听 end 事件，解析 endData（status/output/tokens）返回 200。endData 格式由 worker runner 决定：`{status,output,duration_ms,input_tokens,output_tokens,total_tokens}`。
8. **占位测试重写**——`TestRunStream_PendingThenTimeout`（占位 timeout 事件）→ `TestRunStream_PendingThenEventsAndEnd`（真实 token+end）；`TestRunWait_*` 从轮询 flip status 改为 PublishEnd。URL/状态码/响应头契约不变。
