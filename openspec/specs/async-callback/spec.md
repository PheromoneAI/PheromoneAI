# async-callback Specification

## Purpose

支持两个跨进程协调机制：
1. **异步 MCP Callback**：MCP Server 完成长任务后回调 Gateway，注入 "external_event" 消息让 Agent 继续推理
2. **Run 取消**：用户从 Gateway 发起取消，跨进程通知 Worker 停止执行

两者都遵循"DB 是真理源、Redis 是加速层"原则。所有跨进程数据均经过 PG `runs` 表持久化。

详细背景见 `docs/design/10-async-callback.md`。
## Requirements
### Requirement: 异步 MCP Callback 总流程

系统 SHALL 通过将 callback 转化为新 inject run（写入 `runs` 表）的方式实现跨进程异步回调，不依赖 Gateway 和 Worker 之间的直接通信。

#### Scenario: 完整回调流程

- **WHEN** MCP Server 完成异步任务，调用 `POST {callback_url}` 携带结果 JSON
- **THEN** Gateway 依序：
  1. 解码并验证 callback URL 中的 `ref_token`（JWT），提取 `thread_id`、`run_id`、`tool_call_id`、`mcp_server`、`tool_name`
  2. 校验 URL 路径中的 `thread_id` / `run_id` 与 ref_token 中一致
  3. 调用 `build_external_event_message()` 构造形如：
     ```
     <external_event tool_call_id="{tcid}" tool_name="{tn}" server="{srv}">
     {result_json}
     </external_event>
     ```
     的 SystemMessage
  4. INSERT INTO `runs` 一行新 inject run：
     - `thread_id` = 原 thread_id
     - `assistant_id` = 该 thread 的主 Agent
     - `status` = pending
     - `priority` = 10（比普通任务略高）
     - `metadata_json` 含 `{"source": "external_event", "tool_call_id": "{tcid}"}`
     - `input` 含构造出的 SystemMessage
  5. 默认返回 202 Accepted；若 query 参数 `wait=true` 则阻塞轮询 inject run 完成（最多 60s）后返回 200
- **AND** Worker 通过 Advisory Lock 抢到该 inject run，eino runner 加载 checkpoint，注入 external_event 消息后继续推理

#### Scenario: ref_token 设计

- **WHEN** Worker 调用某 MCP 工具，工具配置了 `callback_enabled=true`
- **THEN** Worker 在请求参数中拼接 callback URL，URL 中 `ref_token` 字段为 JWT：
```json
{
  "thread_id": "...",
  "run_id": "...",
  "tool_call_id": "...",
  "mcp_server": "...",
  "tool_name": "...",
  "iat": <now>,
  "exp": <now + 86400>
}
```
- **AND** 签名算法 HS256，密钥与 JWT_SECRET 共用
- **AND** ref_token 是**无状态**的，Gateway 验证时不查任何持久化记录

#### Scenario: Callback 端点

- **WHEN** MCP Server POST `/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token=...`
- **THEN** Gateway 路由到 callback handler
- **AND** 请求 body 为 JSON 格式工具结果
- **AND** 该端点**不需要 JWT/Bearer/HMAC 鉴权**，仅依赖 `ref_token` 验签

#### Scenario: thread 内串行化

- **WHEN** 原 thread 已有 run status='running'
- **AND** 此时 inject run 被插入（status=pending）
- **THEN** Worker `FetchAndLock` 的 NOT EXISTS 子查询会跳过该 inject run
- **AND** 原 run 完成后，inject run 自动被抢走、续跑

#### Scenario: 重复回调去重

- **WHEN** MCP Server 因网络重试同一 callback URL（同一 `tool_call_id`）
- **THEN** Gateway 检查 `runs` 表：
```sql
SELECT 1 FROM runs
WHERE thread_id = $tid
  AND metadata_json->>'tool_call_id' = $tcid
  AND status IN ('pending', 'running')
LIMIT 1
```
- **AND** 命中则返回 409 Conflict，错误码 `callback_already_inflight`
- **AND** 未命中且历史已成功执行过则返回 200 携带 `{status: "already_processed"}`

---

### Requirement: external_event 消息格式

系统 SHALL 用统一格式将 callback 结果注入 Agent 对话历史，让 LLM 通过 SystemMessage 看到异步工具返回。

#### Scenario: 消息构造

- **WHEN** Gateway 构造 inject 消息
- **THEN** 文本形如：
```
<external_event tool_call_id="call_abc123" tool_name="audit_publish" server="content_audit">
{
  "article_id": "art-001",
  "audit_result": "approved",
  "auditor": "auto"
}
</external_event>
```
- **AND** 消息 role = "system"
- **AND** Worker 加载 inject run 时把此消息追加到 eino state 的对话历史末尾

#### Scenario: 推理继续

- **WHEN** Worker 注入 external_event 后调用 `runner.Resume(ctx, threadID)`
- **THEN** eino 从 checkpoint 加载完整对话状态
- **AND** LLM 看到完整历史 + 新的 external_event SystemMessage
- **AND** 通常 LLM 继续输出最终回答（如"文章审核已通过，已通知用户"）

---

### Requirement: Run 取消总流程

系统 SHALL 通过双通道（Redis Stream + DB 状态字段）实现跨进程取消，主通道实时响应，DB 兜底保证最终一致。

#### Scenario: Gateway 处理取消

- **WHEN** 用户 POST `/api/threads/{tid}/runs/{rid}/cancel`，body 可选 `{action: "interrupt" | "rollback"}`
- **THEN** Gateway 依序：
  1. 校验 RBAC（请求用户是 run 所属 Agent 的 Read 以上）
  2. 校验当前 run 状态：仅 `pending` 或 `running` 允许取消，终态返回 409
  3. UPDATE `runs SET status='interrupted', metadata_json = metadata_json || '{"abort_action":"{action}"}'::jsonb WHERE run_id=$rid AND status IN ('pending','running')`
  4. PUBLISH 到 Redis Stream `XADD run:{rid}:cancel * action {interrupt|rollback}`
  5. 返回 202 Accepted
- **AND** 仅当 step 3 影响行数 > 0 时执行 step 4（避免对终态 run 发取消通知）

#### Scenario: Worker 主通道——监听 Stream

- **WHEN** Worker 开始执行某 run 时
- **THEN** SHALL 启动一个 watchCancel goroutine：
  - 循环 `XREAD BLOCK 1000 STREAMS run:{runID}:cancel $`（1s 超时）
  - 收到任何消息 → 调用 ctx 的 cancel 函数
- **AND** ctx 取消后 eino runner 退出，run 进入 cancel 处理

#### Scenario: Worker 兜底通道——心跳查询

- **WHEN** Worker 心跳协程每 5s 触发
- **THEN** 除了 UPDATE `last_heartbeat_time` 外，SHALL 同时执行：
```sql
SELECT run_id FROM runs
WHERE worker_id = $1 AND status = 'interrupted'
```
- **AND** 对返回的每个 run_id，触发对应 ctx cancel
- **AND** 兜底通道延迟最大 5s，确保 Stream 通道丢失时仍能取消

#### Scenario: eino Runner 收到取消

- **WHEN** Worker 用 `runner.Run(ctx, ...)` 或 `runner.Resume(ctx, ...)`
- **AND** ctx 被 cancel
- **THEN** eino 内部 `adk.WithCancel()` 机制停止下一步执行
- **AND** Worker SHALL 优先使用 eino 原生取消选项 `adk.WithCancel()`，将返回的 `cancelFn` 暴露给 watchCancel goroutine

#### Scenario: 取消的最终状态

- **WHEN** Worker 处理取消后
- **AND** action = `interrupt`
- **THEN** UPDATE `runs SET status='cancelled', completed_at=NOW() WHERE run_id=$rid`
- **AND** 保留 checkpoint，下次同 thread_id 新 run 可 Resume

#### Scenario: rollback 模式

- **WHEN** action = `rollback`
- **THEN** Worker 调用 eino 的 rollback API，将 checkpoint 恢复到本 run 开始前的状态
- **AND** UPDATE status='failed', error_message='Rolled back by user'
- **AND** 后续新 run 不会继承本 run 的中间状态

---

### Requirement: 取消状态机

系统 SHALL 按以下状态机处理取消请求，避免重复或非法操作。

| 当前 status | cancel 后状态 | 备注 |
|------------|--------------|------|
| running, action=interrupt | cancelled | checkpoint 保留，可续跑 |
| running, action=rollback | failed (`Rolled back by user`) | checkpoint 回滚 |
| pending | cancelled | 任务尚未开始 |
| interrupted | interrupted | 幂等，返回 202 |
| success / failed / cancelled / timeout | — | 返回 409 已是终态 |

#### Scenario: 幂等取消

- **WHEN** 同一 run 在 1 秒内被取消两次
- **THEN** 第一次 UPDATE 命中（行数=1）→ PUBLISH cancel → 202
- **AND** 第二次 UPDATE 命中 0 行（status 已变 cancelled）→ 不 PUBLISH → 202（幂等）

#### Scenario: 取消终态拒绝

- **WHEN** 用户取消已完成的 run
- **THEN** UPDATE 影响 0 行
- **AND** Gateway 返回 409 Conflict，错误码 `run_already_terminated`

---

### Requirement: Worker 重启场景的兜底

系统 SHALL 通过 DB 状态字段保证取消的最终一致性，即使 Worker 在收到 cancel 信号前崩溃。

#### Scenario: Worker 崩溃前已写 DB

- **WHEN** Gateway 已 UPDATE status='interrupted' 但 Worker 在收到 XADD 之前崩溃
- **THEN** CronJob 心跳超时巡检（详见 `worker-eino` spec）扫到该 run
- **AND** 因 status='interrupted' 不再属于 running，不重置为 pending
- **AND** 用户的取消已被持久化，最终状态正确

#### Scenario: Stream 已 TTL 时新 Worker 接管

- **WHEN** 某 run 因机器故障被 CronJob 重置为 pending
- **AND** 新 Worker 抢走该 run
- **AND** 此时 Stream `run:{rid}:cancel` 已 TTL（>1h）
- **THEN** 新 Worker 启动 watchCancel 时 `XREAD ... 0`（从头读）即使无历史也无害
- **AND** 兜底通道（心跳查 DB）仍会检测到 status='interrupted' 并取消

---

### Requirement: 取消端点

系统 SHALL 提供以下 API（JWT 鉴权 + Agent Read 以上）。

#### Scenario: 内部 cancel 端点

- **WHEN** 已登录用户 POST `/api/threads/{tid}/runs/{rid}/cancel`，body 可选 `{action: "interrupt" | "rollback"}`，默认 `interrupt`
- **THEN** RBAC 校验通过后按 "Run 取消总流程" 走 UPDATE + XADD
- **AND** 返回 202 Accepted

#### Scenario: 外部 API cancel 端点

- **WHEN** 外部调用 POST `/api/v1/agents/{aid}/runs/{rid}/cancel`（Bearer 或 HMAC 认证）
- **THEN** 行为与内部端点一致，仅鉴权方式不同
- **AND** 返回 202 Accepted

---

### Requirement: 重复 callback 与并发场景

系统 SHALL 处理以下极端场景，保证数据一致性。

#### Scenario: thread 内并发——异步回调到达时 thread 正在执行

- **WHEN** MCP Server callback 到达 Gateway
- **AND** 此时同 thread 已有 run status='running'
- **THEN** Gateway 仍 INSERT inject run（status=pending）
- **AND** Worker 抢任务时 NOT EXISTS 子查询自动跳过此 inject run
- **AND** 原 run 完成后 inject run 自然被抢走

#### Scenario: ref_token 过期

- **WHEN** Callback 携带的 ref_token 已过期（>24h）
- **THEN** Gateway 返回 401 Unauthorized，错误码 `ref_token_expired`
- **AND** 不创建 inject run

#### Scenario: ref_token 与 URL 路径不一致

- **WHEN** URL 中 `thread_id` 与 ref_token payload 不一致
- **THEN** 返回 400 Bad Request，错误码 `ref_token_mismatch`

---

### Requirement: Callback 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `callback_received_total` | Counter | mcp_server, tool_name | 收到 callback 次数 |
| `callback_invalid_total` | Counter | reason | 验签失败 / token 过期 / 路径不匹配等 |
| `callback_duplicate_total` | Counter | mcp_server | 重复回调命中去重 |
| `inject_run_latency_seconds` | Histogram | — | 从 callback 到达到 inject run 被抢走的延迟 |
| `cancel_received_total` | Counter | source | web / api，按调用来源 |
| `cancel_via_stream_total` | Counter | — | 通过 Stream 主通道生效的取消 |
| `cancel_via_heartbeat_total` | Counter | — | 通过心跳兜底通道生效的取消 |

#### Scenario: 指标采集

- **WHEN** Gateway 接收 callback、Worker 处理 inject run、cancel 触发
- **THEN** 对应 Prometheus 指标 SHALL 自增或观测
- **AND** 通过 `GET /metrics` 端点暴露给 Prometheus 抓取

### Requirement: Cancel 通道双重保护

系统 SHALL 通过 Redis Stream（主通道）+ Worker 心跳查询 PG（兜底通道）双重机制实现 run 取消，主通道延迟 ≤ 1s、兜底通道延迟 ≤ 心跳间隔（5s）。

#### Scenario: Stream 主通道实现

- **WHEN** Worker 启动 run 执行时
- **THEN** spawn watchCancel goroutine 执行 `XREAD BLOCK 1000 STREAMS run:{rid}:cancel $`
- **AND** 收到任何 entry → 提取 `action` 字段 → 调本地 cancel fn
- **AND** metric `cancel_via_stream_total` +1
- **AND** goroutine 退出

#### Scenario: 兜底通道实现

- **WHEN** Worker 心跳协程每 5s ticker 触发
- **THEN** 除 batch 心跳外，执行 `SELECT run_id FROM runs WHERE worker_id=$1 AND status='interrupted'`
- **AND** 对返回的每个 run_id，从 CancelRegistry 拿 cancel fn 并调用
- **AND** metric `cancel_via_heartbeat_total` +1

#### Scenario: 双通道幂等

- **WHEN** Stream 通道已触发 cancel 后心跳又扫到同一 run
- **THEN** CancelRegistry 中已被 Unregister
- **AND** 兜底通道查不到 cancel fn，跳过（不重复 cancel）

### Requirement: CancelRegistry 实现

系统 SHALL 在 Worker 内维护全局 `CancelRegistry`（map[run_id]context.CancelFunc），Runner.Execute 启动时 Register，完成时 Unregister，并发安全。

#### Scenario: Register / Unregister 生命周期

- **WHEN** Runner.Execute 开始
- **THEN** registry.Register(run_id, cancelFn)
- **AND** defer registry.Unregister(run_id)

#### Scenario: Cancel 调用

- **WHEN** 心跳协程检测到 status=interrupted 调 `registry.Cancel(run_id)`
- **AND** registry 中存在 cancel fn
- **THEN** 调用该 fn 取消 ctx
- **AND** 返回 true
- **AND** 不主动 Unregister（让 Runner.Execute 的 defer 处理）

#### Scenario: 并发安全

- **WHEN** 多 goroutine 同时调 Register / Cancel / Unregister
- **THEN** 使用 sync.RWMutex 或 sync.Map 保证并发安全
- **AND** 不出现 data race

### Requirement: 内部 Cancel 端点

系统 SHALL 提供 `POST /api/threads/{tid}/runs/{rid}/cancel`，JWT 鉴权 + RBAC（run 所属 Agent 的 Read 以上），写 interrupted + Stream XADD 后返回 202。

#### Scenario: 端点鉴权

- **WHEN** 已登录用户调用内部 cancel
- **THEN** 由 run_id 反查 agent_id → 中间件 `RequireAgentRole("admin","write","read")`

#### Scenario: 写状态 + 通知

- **WHEN** 通过鉴权且 body 含 `action ∈ {interrupt, rollback}`（默认 interrupt）
- **THEN** Gateway 执行 MarkRunInterrupted SQL
- **AND** UPDATE 命中（行数 = 1）→ XADD `run:{rid}:cancel * action {action}` + EXPIRE 3600 → 返回 202

#### Scenario: 终态拒绝

- **WHEN** run 当前 status ∈ {success, failed, cancelled, timeout}
- **THEN** UPDATE 0 行 → 返回 409 `run_already_terminated`

#### Scenario: 已 interrupted 幂等

- **WHEN** run 当前 status=interrupted（被另一个 cancel 已写）
- **THEN** UPDATE 0 行（不在 IN list）→ 但 SELECT 后续 status=interrupted → 返回 202 + body `{idempotent: true}`
- **AND** 不重复 XADD（避免 Stream 累积）

#### Scenario: action 非法

- **WHEN** body `action` 非 interrupt / rollback
- **THEN** 返回 400 `invalid_cancel_action`

### Requirement: 外部 Cancel 端点

系统 SHALL 提供 `POST /api/v1/agents/{aid}/runs/{rid}/cancel`，使用 Authenticator（Bearer / HMAC）鉴权，行为与内部端点一致。

#### Scenario: 端点鉴权

- **WHEN** 外部 cancel 请求
- **THEN** Authenticator 校验 Bearer 或 HMAC（已由 add-agent-credentials 实现）
- **AND** URL agent_id 与 token 关联 agent_id 一致

#### Scenario: run agent_id 校验

- **WHEN** 鉴权通过
- **THEN** SHALL 查 `runs WHERE run_id=$rid AND agent_id=$aid`
- **AND** 不命中 → 404 `run_not_found`（避免用 token A 取消 token B 的 run）

#### Scenario: 写状态 + 通知

- **WHEN** 验证通过
- **THEN** 与内部端点同流程
- **AND** metric `cancel_received_total{source="api"}` +1（内部端点是 `source="web"`）

### Requirement: 状态机最终态

系统 SHALL 在 Worker 完成 cancel 处理后按 action 更新最终状态：interrupt → cancelled，rollback → failed。

#### Scenario: interrupt 完成

- **WHEN** Worker 收到 cancel + ctx 取消 + eino 退出
- **AND** metadata_json.abort_action = "interrupt"
- **THEN** Worker UPDATE runs SET status='cancelled', completed_at=NOW() WHERE run_id=$1 AND status='interrupted'
- **AND** 保留 checkpoint（同 thread_id 后续 run 可 Resume）
- **AND** PublishEnd(type="cancelled")

#### Scenario: rollback 完成

- **WHEN** Worker 收到 cancel + ctx 取消 + eino 退出
- **AND** metadata_json.abort_action = "rollback"
- **THEN** 调用 eino runner 的 rollback API（若可用），否则跳过实际回滚
- **AND** UPDATE runs SET status='failed', error_message='Rolled back by user', completed_at=NOW()
- **AND** PublishEnd(type="failed")

#### Scenario: rollback API 不可用占位

- **WHEN** eino 当前版本未提供 rollback API
- **THEN** Worker 写 `error_message='Rolled back by user (rollback API not yet supported)'`
- **AND** `slog.Warn("rollback_placeholder", run_id)`
- **AND** 后续 eino 升级后切换为完整 rollback（保持 spec / 错误码不变）

### Requirement: Cancel 监控指标

系统 SHALL 暴露以下 Prometheus 指标，便于诊断 Stream / 兜底通道健康度。

#### Scenario: 指标清单

- **WHEN** Gateway / Worker 启动
- **THEN** 注册指标：
  - `cancel_received_total{source}` — source ∈ {web, api}
  - `cancel_via_stream_total` — 主通道触发计数
  - `cancel_via_heartbeat_total` — 兜底通道触发计数
- **AND** 通过 `/metrics` 暴露

#### Scenario: 告警比例

- **GIVEN** Phase 10 监控 proposal 中告警规则
- **WHEN** `cancel_via_heartbeat_total / cancel_received_total > 0.10` 持续 5 分钟
- **THEN** P2 告警，提示 Stream 通道异常

### Requirement: Stream 替换 Pub/Sub cancel

系统 SHALL 将 `add-streambridge-redis` 中的 cancel 通道实现从 Pub/Sub 切换为 Redis Stream（XADD/XREAD），`streambridge.Publisher.PublishCancel` 与 `Subscriber.SubscribeCancel` 接口签名保持兼容。

#### Scenario: PublishCancel 实现切换

- **WHEN** `Publisher.PublishCancel(ctx, runID)` 调用
- **THEN** 内部执行 `XADD run:{runID}:cancel * action interrupt` + `EXPIRE 3600`
- **AND** SHALL NOT PUBLISH 到 Pub/Sub 频道
- **AND** 接口签名（参数 / 返回）不变

#### Scenario: SubscribeCancel 实现切换

- **WHEN** `Subscriber.SubscribeCancel(ctx, runID)` 调用
- **THEN** 内部启动 goroutine 执行 `XREAD BLOCK 1000 STREAMS run:{runID}:cancel $`
- **AND** 收到任意 entry → 写 channel 一次 → 关闭 channel + return
- **AND** ctx 取消时立即退出
- **AND** 接口签名（返回 `<-chan struct{}`）不变

#### Scenario: 兼容性保证

- **GIVEN** 调用方 Worker / cancel handler
- **WHEN** 升级实现后
- **THEN** 调用代码不变（接口稳定）
- **AND** PublishCancel 调用方仍能取消 run
- **AND** SubscribeCancel 仍能阻塞监听

### Requirement: ref_token JWT 实现

系统 SHALL 在 `internal/agent/callback/ref_token.go` 提供 ref_token 签发与验签函数，使用 HS256 算法、JWT_SECRET 共享密钥、24h TTL。

#### Scenario: 签发

- **WHEN** Worker 调用某 MCP 工具且配置 `callback_enabled=true`
- **THEN** 调 `SignRefToken(secret, claims, 24h)` 生成 ref_token
- **AND** claims 含 `thread_id, run_id, tool_call_id, mcp_server, tool_name, iat, exp`
- **AND** 算法 HS256

#### Scenario: 验签

- **WHEN** Gateway 收到 callback 请求
- **THEN** 调 `VerifyRefToken(secret, token)` 验签
- **AND** 失败时返回 401 `ref_token_invalid`

#### Scenario: 过期

- **WHEN** ref_token 已过 exp
- **THEN** VerifyRefToken 返回错误（含 ErrExpired 标识）
- **AND** Gateway 返回 401 `ref_token_expired`

#### Scenario: 路径一致性

- **WHEN** claims.ThreadID ≠ URL `thread_id` 或 claims.RunID ≠ URL `run_id`
- **THEN** 返回 400 `ref_token_mismatch`

### Requirement: Worker 端 callback URL 注入

系统 SHALL 在 Worker 调用 MCP 工具前检查工具配置，若 `callback_enabled=true` 则在工具参数中注入 callback URL（含 ref_token）。

#### Scenario: 检测 callback_enabled

- **WHEN** Worker 准备调用 MCP 工具
- **AND** 对应 `mcp_servers.callback_enabled = TRUE` 且 `callback_param_name` 非空
- **THEN** 构造 callback URL：`{worker.callback_base_url}/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={signed}`
- **AND** 在工具参数中注入：`args[callback_param_name] = callback_url`

#### Scenario: 不启用 callback

- **WHEN** `callback_enabled = FALSE` 或 `callback_param_name` 为空
- **THEN** Worker 正常调用工具，不注入 callback URL
- **AND** 工具按同步方式返回结果

#### Scenario: callback_base_url 配置

- **GIVEN** `config.worker.callback_base_url` 必须配置
- **WHEN** Worker 启动且 callback_base_url 为空
- **THEN** 启动期 WARN（不阻塞启动，因为 callback 是可选能力）
- **AND** Worker 运行期若遇到 callback_enabled tool 且 base_url 为空 → fail run + error_message="callback_base_url_not_configured"

### Requirement: Callback HTTP 端点

系统 SHALL 提供 `POST /api/v1/callbacks/mcp/:thread_id/:run_id`，不经过 Authenticator，仅经过限流 + ref_token 验签，验签通过后构造 inject run。

#### Scenario: 路由组装

- **WHEN** Gateway 启动
- **THEN** 注册 `/api/v1/callbacks/mcp` 路由组，仅经过限流中间件
- **AND** SHALL NOT 经过 Authenticator（外部 MCP 无 AK/SK）

#### Scenario: 请求 body

- **WHEN** MCP server POST 该端点
- **THEN** body 是 JSON 工具结果
- **AND** Gateway 接受 `Content-Type: application/json`

#### Scenario: 重复回调命中 inflight

- **WHEN** 验签通过且 `SELECT 1 FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND status IN ('pending','running')` 命中
- **THEN** 返回 409 `callback_already_inflight`
- **AND** metric `callback_duplicate_total{mcp_server}` +1

#### Scenario: 重复回调命中已处理

- **WHEN** 当前无 inflight，但 `SELECT 1 ... status='success'` 命中
- **THEN** 返回 200 + body `{status: "already_processed"}`
- **AND** 不创建新 inject run

#### Scenario: 历史失败时允许重试

- **WHEN** 当前无 inflight，且最近一次 run status ∈ {failed, cancelled, timeout}
- **THEN** 创建新 inject run（允许 MCP 重试驱动 Agent 重新处理）

#### Scenario: thread 不存在

- **WHEN** URL `thread_id` 在 `threads_meta` 或 `runs` 中不存在
- **THEN** 返回 404 `callback_target_thread_not_found`

### Requirement: inject run 构造

系统 SHALL 将 callback 转化为新 inject run 插入 `runs` 表，priority=10 高于普通 run，metadata 含 `source: "external_event"` 与 tool_call_id 字段。

#### Scenario: 字段填充

- **WHEN** 验签通过且去重通过
- **THEN** INSERT runs 行：
  - `run_id = "run-" + nanoid(12)`
  - `thread_id` 复用 URL 路径中的
  - `agent_id` 复用原 run 的 agent_id（SELECT FROM runs）
  - `status = "pending"`
  - `priority = 10`
  - `input_json` 含构造好的 external_event SystemMessage
  - `metadata_json = {"source":"external_event", "tool_call_id":"...", "mcp_server":"...", "tool_name":"..."}`
- **AND** metric `callback_received_total{mcp_server, tool_name}` +1

#### Scenario: external_event 消息格式

- **WHEN** 构造 SystemMessage
- **THEN** 内容形如：
```
<external_event tool_call_id="{tcid}" tool_name="{tname}" server="{server}">
{result_body_json}
</external_event>
```
- **AND** Message.Role = "system"
- **AND** Worker eino Resume 时此消息追加到对话历史末尾

### Requirement: thread 串行化保证

系统 SHALL 通过 Worker FetchAndLock 的 NOT EXISTS 子查询保证 inject run 不与原 thread 当前 running run 并发执行。

#### Scenario: 原 run 进行中

- **WHEN** Gateway 插入 inject run 时原 thread 已有 status='running' 的 run
- **THEN** Worker FetchAndLock 跳过此 inject run（不抢）
- **AND** inject run 在 pending 队列等待

#### Scenario: 原 run 完成后

- **WHEN** 原 run 进入终态后下一次 Worker 主循环
- **THEN** FetchAndLock 优先抢 inject run（priority=10 高于 0）
- **AND** Worker 抢到后 `runner.Resume(ctx, thread_id)` 续跑

#### Scenario: 跨 thread 并发不影响

- **WHEN** Thread A 有 inject run pending，Thread B 也有 普通 run pending
- **THEN** 两个 Worker 副本可同时各抢一个（不相互阻塞）

### Requirement: wait=true 同步等待

系统 SHALL 在 callback 请求 query `wait=true` 时阻塞等待 inject run 达到终态（最多 60s），便于 MCP server 同步调试场景。

#### Scenario: wait=true 命中

- **WHEN** query `wait=true`
- **THEN** Gateway 写 inject run 后轮询（v0.1 占位 200ms / Phase 6 后 Subscriber 实时唤醒）
- **AND** inject run 达到 {success, failed, cancelled} → 返回 200 + 完整 run 信息

#### Scenario: wait=true 超时

- **WHEN** 60s 内 inject run 仍未终态
- **THEN** 返回 504 `callback_wait_timeout`
- **AND** inject run 保留（不取消，Worker 继续处理）

#### Scenario: wait=false 默认

- **WHEN** 无 `wait` 或 `wait=false`
- **THEN** Gateway 立即返回 202 + body `{inject_run_id}`
- **AND** 不等待

### Requirement: Callback 指标

系统 SHALL 暴露以下 Prometheus 指标，便于诊断 callback 链路。

#### Scenario: 指标清单

- **WHEN** Gateway 启动且 callback handler 注册
- **THEN** 注册指标：
  - `callback_received_total{mcp_server, tool_name}` — 收到 callback 次数
  - `callback_invalid_total{reason}` — reason ∈ {token_invalid, token_expired, mismatch}
  - `callback_duplicate_total{mcp_server}` — 重复回调命中去重
  - `inject_run_latency_seconds` (Histogram) — callback 到达 → inject run 被抢走的延迟
- **AND** 通过 `/metrics` 暴露

### Requirement: 错误码

系统 SHALL 在 callback 子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** callback 端点错误
- **THEN** 错误码 ∈ 下列集合：
  - `ref_token_invalid` (401)
  - `ref_token_expired` (401)
  - `ref_token_mismatch` (400)
  - `callback_already_inflight` (409)
  - `callback_target_thread_not_found` (404)
  - `callback_wait_timeout` (504)
- **AND** 错误响应 body `{error, message, trace_id}`

### Requirement: callback_base_url 配置

系统 SHALL 在 `config.worker.callback_base_url` 提供 Worker 拼接 callback URL 时使用的 base URL，K8s 环境通过 Service / Ingress 域名注入。

#### Scenario: 配置项

- **WHEN** Worker 启动
- **THEN** 读 `config.worker.callback_base_url`
- **AND** 形如 `https://api.example.com` 或 `http://gateway.pheromoneai.svc.cluster.local:8080`

#### Scenario: 空值警告

- **WHEN** `callback_base_url` 为空且 Worker 没有 callback_enabled tool 注册
- **THEN** 启动期 WARN 不阻塞
- **AND** 运行期若遇 callback_enabled tool 且 base_url 空 → fail run + error_message=`callback_base_url_not_configured`

