# Spec Delta: agent-platform

## MODIFIED Requirements

### Requirement: POST /runs/stream 占位行为

系统 SHALL 在 v0.1 完整实现阶段将外部 `/api/v1/agents/{id}/runs/stream` SSE 端点接通 Redis Stream 订阅，发送 pending 事件后转发实时事件直至 end，并支持 `Last-Event-ID` 重连。

#### Scenario: SSE 响应头

- **WHEN** 端点开始响应
- **THEN** 响应头包含：
  - `Content-Type: text/event-stream`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`

#### Scenario: pending → 实时事件 → end

- **WHEN** 认证通过且写 runs 成功
- **THEN** 立即发送 `event: pending\ndata: {"run_id":"run-xxx"}\n\n`
- **AND** 订阅 `streambridge.Subscriber.Subscribe(ctx, run_id, "")`
- **AND** 收到事件按 `FormatSSEFrame` 序列化后写入响应并 Flush
- **AND** 收到 end 事件后写入 end 帧后关闭连接

#### Scenario: Last-Event-ID 重连续传

- **WHEN** 浏览器重连请求带 header `Last-Event-ID: 0-5`
- **THEN** Gateway 调 `Subscribe(ctx, run_id, "0-5")`
- **AND** 仅推送 entry_id > "0-5" 的事件
- **AND** 不重发 0-5 自身

#### Scenario: Stream 过期 410

- **WHEN** Last-Event-ID 不在 Stream 范围内（已 TTL 过期）
- **THEN** Subscribe 返回 `ErrEventLogExpired`
- **AND** Gateway 在升级 SSE 前返回 410 `event_log_expired`，body 标准 JSON
- **AND** 客户端 fallback REST `GET /runs/{rid}`

#### Scenario: 心跳保活

- **WHEN** SSE 连接建立后
- **THEN** Gateway 每 15s 发送 `: heartbeat\n\n` SSE 注释行
- **AND** EventSource 客户端 onmessage 不会被触发

#### Scenario: 客户端断连立即清理

- **WHEN** ctx.Done()
- **THEN** 取消 Subscriber 订阅
- **AND** handler 立即返回
- **AND** runs 行保留（Worker 仍执行）

### Requirement: POST /runs/wait 占位行为

系统 SHALL 在完整实现阶段将外部 `/api/v1/agents/{id}/runs/wait` 改用 Redis Pub/Sub 实时唤醒，监听 end 事件后立刻返回结果，最大等待 5 分钟超时返回 504。

#### Scenario: 实时唤醒返回

- **WHEN** 写 runs 成功
- **THEN** Gateway 调 `Subscribe(ctx, run_id, "")` 监听
- **AND** 收到 end 事件后从 endData 解析 status / output / usage
- **AND** 200 + JSON 返回

#### Scenario: 5 分钟超时

- **WHEN** 5 分钟内未收到 end 事件
- **THEN** 返回 504 `run_timeout`
- **AND** runs 行保留（Worker 仍可继续）

#### Scenario: 升级延迟

- **GIVEN** Phase 6 完整实现前 wait 用 1s 轮询，平均延迟 ~500ms
- **WHEN** Phase 6 部署后
- **THEN** 平均延迟降至 ~20ms（受 streambridge 微批量窗口主导）
- **AND** URL / 响应体结构不变（向后兼容）

## ADDED Requirements

### Requirement: 沙盒 SSE 端点

系统 SHALL 提供 `POST /api/agents/{name}/sandbox/runs/stream`，使用 JWT 鉴权，自动写入 `metadata_json.sandbox=true` 并强制 thread_id 带 `sandbox-` 前缀，绕过 Agent published 状态校验。

#### Scenario: 端点路径与鉴权

- **GIVEN** 路径 `POST /api/agents/{name}/sandbox/runs/stream`
- **WHEN** 已登录用户访问
- **THEN** 中间件依序：登录校验 + `RequireAgentRole("admin","write")` + handler
- **AND** 不使用外部 AK/SK 或 Bearer

#### Scenario: thread_id 强制前缀

- **WHEN** body 含 `thread_id` 且不以 `sandbox-` 开头
- **THEN** 返回 400 `sandbox_thread_id_invalid`
- **AND** 不写 runs

#### Scenario: thread_id 自动生成

- **WHEN** body 未提供 `thread_id`
- **THEN** Gateway 生成 `"sandbox-" + agent_id + "-" + user_id + "-" + nanoid(8)`
- **AND** 每次新建（不复用历史 thread）

#### Scenario: metadata 字段

- **WHEN** 写 runs 时
- **THEN** `metadata_json` 含：
  - `source: "sandbox"`
  - `sandbox: true`
  - `operator_user_id: <当前 user_id>`
  - `client_ip`, `client_ua`

#### Scenario: status 校验跳过

- **WHEN** 沙盒访问 status=draft / disabled 的 Agent
- **THEN** Gateway 不返回 403 agent_disabled
- **AND** runs 正常写入 + Worker 执行（Worker 检测 metadata.sandbox=true 后跳过 published 检查）

#### Scenario: 已软删 Agent 不允许沙盒

- **WHEN** Agent.deleted_at IS NOT NULL
- **THEN** 返回 404 `agent_not_found`（沙盒不允许访问已删 Agent）

### Requirement: 内部 join SSE 端点

系统 SHALL 提供 `GET /api/threads/{tid}/runs/{rid}/join`，使用 JWT + Agent RBAC（read 以上）鉴权，用于 Web 前端重连 / 多设备同步查看 Agent 实时输出。

#### Scenario: 鉴权链

- **WHEN** 已登录用户访问 join 端点
- **THEN** Gateway 由 run_id 反查 agent_id
- **AND** 中间件 `RequireAgentRole("admin","write","read")` 校验

#### Scenario: 续传支持

- **WHEN** 请求带 `Last-Event-ID: 0-5`
- **THEN** 同 RunStream，按 lastEventID 续传

#### Scenario: 已结束 run 立即返回 end

- **WHEN** 加入一个已 status=success/failed/cancelled 的 run
- **AND** Stream 仍在 TTL 内
- **THEN** XREAD 拉取已有事件后立刻收到 end 事件
- **AND** SSE 客户端正常关闭

#### Scenario: 已超 TTL 的 run

- **WHEN** join 一个 Stream 已过期的 run（> 1h）
- **AND** Last-Event-ID 不在 Stream
- **THEN** 返回 410 `event_log_expired`
- **AND** 客户端 fallback REST `GET /api/threads/{tid}/runs/{rid}` 获取最终结果
