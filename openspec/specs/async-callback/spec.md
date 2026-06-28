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
