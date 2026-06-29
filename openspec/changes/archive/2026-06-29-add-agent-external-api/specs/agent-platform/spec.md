# Spec Delta: agent-platform

## ADDED Requirements

### Requirement: 外部 API 路由组装配

系统 SHALL 在 Gateway 暴露 `/api/v1` 路由组，中间件链按 `限流（占位）→ Authenticator → handler` 顺序装配，与内部 `/api/` 路由独立。

#### Scenario: 路由组隔离

- **WHEN** 请求路径以 `/api/v1/agents/...` 开头
- **THEN** 经过外部认证中间件（Bearer / HMAC）
- **AND** 不经过内部 JWT 鉴权（OIDC 会话）

#### Scenario: 中间件链

- **WHEN** 外部请求进入 `/api/v1` 路由组
- **THEN** 依次执行：
  1. 限流中间件（v0.1 占位 passthrough，由 `add-rate-limit-quota` 替换）
  2. Authenticator（来自 `add-agent-credentials`）
  3. handler

#### Scenario: 内部路由不受影响

- **WHEN** 请求路径以 `/api/teams/...` 或 `/api/agents/...`（不含 /v1）开头
- **THEN** 走原有 JWT 鉴权链，本 proposal 不修改

### Requirement: runs 表写入与 metadata_json 填充

系统 SHALL 在 stream / wait 入口写一行 `runs` 表（status=pending），并填充 `metadata_json` 含来源 / 客户端信息 / 认证方法。

#### Scenario: CreateRun 字段

- **WHEN** 外部端点接收到合法请求
- **THEN** INSERT runs 行：
  - `run_id` = `"run-" + nanoid(12)`
  - `agent_id` = URL 路径中的 agent_id
  - `thread_id` = body 中 thread_id 或自动生成 `"external-" + agent_id + "-" + nanoid(12)`
  - `status` = `"pending"`
  - `input_json` = body.input 序列化
  - `metadata_json` = `{"source":"external_api", "client_ip":..., "client_ua":..., "auth_method":"bearer"|"hmac"}`
  - `created_at` = NOW()

#### Scenario: thread_id 默认值

- **WHEN** body 不含 `thread_id` 字段或为空字符串
- **THEN** 自动生成 `"external-" + agent_id + "-" + nanoid(12)`
- **AND** 不复用历史 thread

#### Scenario: metadata_json 防注入

- **WHEN** body 携带 `metadata` 字段
- **THEN** 该字段被忽略
- **AND** Gateway 仅写入服务端生成的 metadata（避免客户端伪装 source / client_ip）

#### Scenario: client_ip 取值

- **WHEN** 请求经过 K8s ingress 或反向代理
- **THEN** Gateway 从 X-Forwarded-For 取最后一跳作为 client_ip
- **AND** 直连场景使用 RemoteAddr

### Requirement: Agent 状态校验

系统 SHALL 在 CreateRun 前调用 `agent.RequirePublished(ctx, store, agent_id)` 二次校验 Agent 状态，避免 disabled / archived / 软删 Agent 被外部 API 调用。

#### Scenario: status=published 放行

- **WHEN** Agent.status = "published" 且 deleted_at IS NULL
- **THEN** CreateRun 继续

#### Scenario: status=draft / disabled / archived

- **WHEN** Agent.status ∈ {draft, disabled, archived}
- **THEN** 返回 403 `agent_disabled`
- **AND** 不写 runs 行

#### Scenario: 已软删

- **WHEN** Agent.deleted_at IS NOT NULL
- **THEN** 返回 404 `agent_not_found`
- **AND** 与 `disabled` 区分以便客户端日志诊断

### Requirement: POST /runs/stream 占位行为

系统 SHALL 在 v0.1 占位阶段实现 SSE 流式端点，发送 `pending` 事件后保持连接 30 秒，再发送 `timeout` 事件后关闭；完整 SSE 转发由 `add-gateway-sse-and-sandbox` 替换。

#### Scenario: SSE 响应头

- **WHEN** 端点开始响应
- **THEN** 响应头包含：
  - `Content-Type: text/event-stream`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`

#### Scenario: pending 事件

- **WHEN** runs 行写入成功
- **THEN** 立即发送 `event: pending\ndata: {"run_id":"run-xxx"}\n\n`

#### Scenario: 占位超时事件

- **WHEN** pending 后 30 秒内 Phase 6 未接管（Redis 订阅不存在）
- **THEN** 发送 `event: timeout\ndata: {"message":"worker_not_implemented"}\n\n`
- **AND** 关闭 SSE 连接

#### Scenario: 客户端断连立即返回

- **WHEN** ctx.Done() 触发（客户端关闭连接）
- **THEN** handler 立即返回
- **AND** runs 行保留（不清理）

### Requirement: POST /runs/wait 占位行为

系统 SHALL 在 v0.1 占位阶段实现 wait 端点，写 runs 后轮询 `runs.status`（每秒），命中终态返回 200，5 分钟超时返回 504；Phase 6 升级为 Redis Pub/Sub 实时唤醒。

#### Scenario: status 终态

- **WHEN** 轮询过程中 `runs.status ∈ {completed, failed, canceled}`
- **THEN** 立即返回 200 + 完整 run 信息（含 output_json, usage_json, error_message?）

#### Scenario: 超时

- **WHEN** 写入 5 分钟后仍未达终态
- **THEN** 返回 504 `run_timeout`
- **AND** runs 行保留（Worker 仍可继续执行）

#### Scenario: ctx 取消

- **WHEN** ctx.Done() 触发
- **THEN** 立即返回 499（约定）或 ctx error
- **AND** 不影响 runs 行后续执行

#### Scenario: 轮询频率

- **WHEN** wait 进入等待阶段
- **THEN** 每秒查 SELECT status FROM runs WHERE run_id=$1 AND agent_id=$2
- **AND** 单次查询不带 LOCK，纯只读

### Requirement: GET /runs/{rid} 查询

系统 SHALL 在 `GET /api/v1/agents/{id}/runs/{rid}` 返回 run 完整状态，未命中或跨 Agent 查询返回 404。

#### Scenario: 命中返回

- **WHEN** URL `agent_id` 与 `run_id` 在 runs 表匹配且认证通过
- **THEN** 返回 200 + JSON：
  - `run_id`, `agent_id`, `thread_id`, `status`
  - `started_at`, `completed_at`（可能为 null）
  - `output_json`（status=completed 时）
  - `usage_json`（status=completed 时）
  - `error_message`（status=failed 时）

#### Scenario: 跨 Agent 查询

- **WHEN** URL agent_id 与 runs.agent_id 不一致
- **THEN** 返回 404 `run_not_found`
- **AND** SHALL NOT 返回任何 run 信息（防止枚举）

#### Scenario: 不存在

- **WHEN** run_id 不存在
- **THEN** 返回 404 `run_not_found`

### Requirement: 入参校验

系统 SHALL 在 stream / wait 入口校验 body 必含非空 input 数组，thread_id 长度合法。

#### Scenario: input 缺失

- **WHEN** body 不含 `input` 字段或为空数组
- **THEN** 返回 400 `empty_input`

#### Scenario: thread_id 长度

- **WHEN** body 含 `thread_id` 但长度 > 128 或含控制字符
- **THEN** 返回 400 `invalid_thread_id`

#### Scenario: body 大小限制

- **WHEN** body 超过全局 `MaxBodySize`（默认 10MB）
- **THEN** Gin 返回 413 `request_entity_too_large`（由 `bootstrap-http-server` 中间件处理）

### Requirement: 外部 API 错误码集合

系统 SHALL 在外部 API 子域使用统一错误码：

#### Scenario: 错误码表

- **WHEN** 外部 API 错误发生
- **THEN** 错误码 ∈ 下列集合（含 add-agent-credentials 透传的认证错误）：
  - `empty_input` (400)
  - `invalid_thread_id` (400)
  - `agent_disabled` (403)
  - `agent_not_found` (404)
  - `run_not_found` (404)
  - `run_timeout` (504)
  - 透传 401: `unauthorized` / `signature_invalid` / `nonce_reused` / `timestamp_drift` / `agent_mismatch`
- **AND** 错误响应统一 body `{error, message, trace_id}`

### Requirement: Phase 6 替换契约稳定

系统 SHALL 在占位实现升级为 Phase 6 完整实现时保持路由 URL、HTTP 状态码、错误码、响应字段结构不变，客户端无需修改。

#### Scenario: 升级后兼容

- **GIVEN** 客户端已基于占位实现集成
- **WHEN** Phase 6 部署完成
- **THEN** 同一调用：
  - 路径 / Headers / body 不变
  - stream 端点开始返回真实 token / thinking / tool_call 事件，而非仅 pending + timeout
  - wait 端点不再 5 分钟超时（除非 run 真的超时），实时返回结果
- **AND** 客户端基于 spec 编写的解析逻辑仍兼容
