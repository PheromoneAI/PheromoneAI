# Spec Delta: redis-streambridge

## ADDED Requirements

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
