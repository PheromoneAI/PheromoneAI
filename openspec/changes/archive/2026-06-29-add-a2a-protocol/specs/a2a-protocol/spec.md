# Spec Delta: a2a-protocol

## ADDED Requirements

### Requirement: Agent Card 自动生成与刷新

系统 SHALL 在 Agent publish 时构造 Agent Card 写入 `agents.agent_card`，PATCH 影响 card 字段（name / description / visibility / skills）时同步刷新。

#### Scenario: publish 触发

- **WHEN** publish handler 把 status 改为 published
- **THEN** 在同事务内调用 `BuildAgentCard(ctx, tx, agent_id)` 构造 card JSONB
- **AND** UPDATE agents SET agent_card = $card

#### Scenario: PATCH 字段触发

- **WHEN** PATCH 修改 `name` / `description` / `visibility`
- **THEN** handler 调 BuildAgentCard 刷新
- **AND** PATCH 不影响 card 字段时（如 tool_groups）不刷新

#### Scenario: PUT skills 触发

- **WHEN** PUT `/api/agents/{name}/skills` 修改 skills 关联
- **THEN** 同事务调 BuildAgentCard 刷新（skills 字段在 card 中）

#### Scenario: Card 字段填充

- **WHEN** BuildAgentCard 被调用
- **THEN** 返回 JSON 含：
  - `name`, `description`, `url`, `provider="pheromoneai"`
  - `visibility`, `team_id`
  - `capabilities: {streaming: true, pushNotifications: false}`
  - `skills: [{name, description, inputModes, outputModes}, ...]`
  - `defaultInputModes: ["text/plain", "application/json"]`
  - `defaultOutputModes: ["text/plain", "application/json"]`
  - `securitySchemes: ["bearer", "aksk"]`
  - `protocolVersion: "0.3.0"`

#### Scenario: 失败不阻塞

- **WHEN** BuildAgentCard 内部错误（如 JOIN skills 失败）
- **THEN** `slog.Warn("agent_card_rebuild_failed", agent_id, err)`
- **AND** 保留旧 agent_card 不变
- **AND** publish / PATCH 主流程不报错

### Requirement: Service Token 颁发与验签

系统 SHALL 让 Worker 在启动每个 Agent run 时颁发短期（1h）Service Token，含 agent_id + team_id，用于该 run 内 a2a_call 工具向 Gateway 调用 A2A 端点。

#### Scenario: 颁发

- **WHEN** Runner.Execute 加载 Agent A 配置完成
- **THEN** 调 `SignServiceToken(secret, A.agent_id, A.team_id, 1*time.Hour)` 得 token
- **AND** token 通过 ctx 传入 a2a_call 工具

#### Scenario: 携带

- **WHEN** a2a_call 工具向 Gateway 发起 HTTP 请求
- **THEN** header 含 `X-Service-Token: <token>`
- **AND** SHALL NOT 同时携带 Bearer 或 HMAC

#### Scenario: Gateway 验签

- **WHEN** A2A 端点收到请求带 X-Service-Token
- **THEN** Gateway 调 `VerifyServiceToken(secret, token)`
- **AND** 失败 → 401 `service_token_invalid`
- **AND** 过期 → 401 `service_token_expired`
- **AND** 通过 → ctx 写入 `caller_agent_id`, `caller_team_id`

### Requirement: A2A 端点

系统 SHALL 提供以下 Gateway 端点，支持内部 Service Token 与外部 Bearer / HMAC 鉴权三选一。

#### Scenario: 端点清单

- **GIVEN** Gateway 启动
- **THEN** SHALL 注册：
  - `GET /agents/{agent_id}/.well-known/agent-card.json` (JWT 鉴权 + 可见性)
  - `GET /a2a/agents` (JWT / Service Token / Bearer)
  - `POST /a2a/tasks/send` (JWT / Service Token / Bearer / HMAC)
  - `POST /a2a/tasks/get` (同 send)
  - `POST /a2a/tasks/cancel` (同 send)

#### Scenario: 鉴权三选一

- **WHEN** A2A 端点收到请求
- **THEN** 中间件依序检查：
  1. `Authorization: Bearer agt-*` → 走 Bearer
  2. `X-Service-Token` → 走 Service Token
  3. JWT cookie / Authorization: Bearer eyJ* → 走 JWT
  4. HMAC headers → 走 HMAC
- **AND** 任一通过则 ctx 含 caller_agent_id

#### Scenario: tasks/send 流程

- **WHEN** POST `/a2a/tasks/send` body `{agent_id, message, session_id?, wait_mode, webhook_url?}`
- **THEN** Gateway 校验目标 Agent.status=published 且可见性允许
- **AND** session_id 处理：
  - 缺省 → 生成 `"a2a-session-" + nanoid(12)`
  - 非缺省 → 校验同 caller 拥有该 session
- **AND** INSERT runs：
  - `thread_id = a2a_session_id`
  - `caller_agent_id` (from ctx, 可能为 null 表示用户直接调)
  - `caller_run_id` (from Service Token 携带的，可选)
  - `a2a_session_id`, `a2a_wait_mode`
  - `metadata_json.a2a_task = true`
  - `webhook_url` 字段（若提供）
- **AND** 返回 200 + `{task_id, status:"pending", session_id}`

#### Scenario: 可见性拒绝

- **WHEN** caller 不在目标 Agent 所属 Team 且 Agent.visibility=private
- **THEN** 返回 403 `agent_not_visible`

#### Scenario: 目标 Agent disabled

- **WHEN** 目标 Agent.status ∈ {draft, disabled, archived}
- **THEN** 返回 403 `a2a_target_disabled`

#### Scenario: tasks/get

- **WHEN** POST `/a2a/tasks/get` body `{task_id}`
- **THEN** SELECT runs，校验 caller_agent_id（or 用户 JWT 关联）有权访问
- **AND** 返回 `{task_id, status, agent_id}` + status=success 时附 `result` (output_json)
- **AND** failed 时附 `error` (error_message)
- **AND** 不在权限范围 → 404 `a2a_target_not_found`

#### Scenario: tasks/cancel

- **WHEN** POST `/a2a/tasks/cancel` body `{task_id, action?}`
- **THEN** 复用 `add-run-cancel-mechanism` 的 cancelRun helper
- **AND** 鉴权 caller 必须是 run 的 caller 或目标 Agent Admin

### Requirement: .well-known/agent-card.json 端点

系统 SHALL 提供公开 `.well-known` 端点暴露 Agent Card，访问权限按可见性过滤（public 全平台可见，private 仅同 Team）。

#### Scenario: public Agent

- **WHEN** 任意已登录用户 GET `/agents/{aid}/.well-known/agent-card.json`
- **AND** Agent.visibility = public
- **THEN** 返回 agent_card JSONB

#### Scenario: private 同 Team

- **WHEN** 调用方所属 Team = Agent.team_id 且 Agent.visibility = private
- **THEN** 返回 agent_card

#### Scenario: private 跨 Team

- **WHEN** 调用方 Team ≠ Agent.team_id 且 Agent.visibility = private
- **THEN** 返回 403 `agent_not_visible`

#### Scenario: 已软删

- **WHEN** Agent.deleted_at IS NOT NULL
- **THEN** 返回 404 `a2a_target_not_found`

### Requirement: discover_agents 工具实现

系统 SHALL 实现 `discover_agents` eino 工具，按 caller 可见性过滤 + 多维度（skill / keyword / mode）筛选，注入到每个 Agent 工具列表（不可禁用）。

#### Scenario: 工具签名

- **WHEN** Worker 构建 Agent 工具列表
- **THEN** 总是注入 `discover_agents` 工具，参数 `skill?, input_mode?, output_mode?, keyword?`
- **AND** 即使 Agent.tool_groups = [] 也注入

#### Scenario: SQL 查询

- **WHEN** Agent A 调 `discover_agents(skill="translation")`
- **THEN** 执行带可见性过滤的 SELECT，自动排除 A 自身
- **AND** ILIKE 模糊匹配 keyword
- **AND** 返回 50 条 Agent Card 列表（脱敏）

#### Scenario: 排除自己

- **WHEN** caller_agent_id = "agent-A"
- **THEN** WHERE agent_id != 'agent-A'

#### Scenario: 指标记录

- **WHEN** discover_agents 被调用
- **THEN** metric `a2a_discover_calls_total{caller_agent}` +1

### Requirement: a2a_call 工具实现

系统 SHALL 实现 `a2a_call` 工具，注入到每个 Agent 工具列表，支持同步 / 异步两种模式。

#### Scenario: 工具签名

- **WHEN** Worker 构建 Agent 工具列表
- **THEN** 注入 `a2a_call(agent_id, message, session_id?, wait?, timeout_seconds?, webhook_url?)`
- **AND** wait 默认 true, timeout_seconds 默认 300

#### Scenario: 同步调用流程

- **WHEN** wait=true
- **THEN** 工具内部：
  1. POST `/a2a/tasks/send` 含 caller Service Token
  2. 得 task_id
  3. SELECT runs.status，已终态 → 直接返回结果
  4. 否则 SUBSCRIBE `run:{task_id}:status`
  5. 收到 status 变更消息后 SELECT 拿最终 output
  6. 超时（默认 300s）→ 调 `/a2a/tasks/cancel` + 抛 A2ATimeoutError
- **AND** 返回 `{status, result?, error?}` 给 LLM

#### Scenario: 异步调用流程

- **WHEN** wait=false
- **THEN** 工具内部 POST `/a2a/tasks/send` body `wait_mode=false`
- **AND** 立即返回 `{task_id, status: "pending"}` 给 LLM

#### Scenario: 指标记录

- **WHEN** a2a_call 完成
- **THEN** metric `a2a_tasks_total{caller_agent, target_agent, wait_mode, status}` +1
- **AND** `a2a_call_latency_seconds{wait_mode}` 观测

### Requirement: 同步等待 Pub/Sub

系统 SHALL 让 Worker 在 UPDATE runs 终态后同步 `PUBLISH run:{rid}:status "<status>"`，唤醒所有 a2a_call 等待者。

#### Scenario: Worker 发布

- **WHEN** Worker UpdateRunStatus 把 run 改为 {success, failed, cancelled, timeout}
- **THEN** 紧接执行 `PUBLISH run:{rid}:status "<status>"`
- **AND** Pub/Sub 唤醒订阅者

#### Scenario: a2a_call SUBSCRIBE 前查询

- **WHEN** a2a_call 同步等待
- **THEN** 先 SELECT status（防止 Worker 已完成 + SUBSCRIBE 漏消息）
- **AND** 仍 running 时再 SUBSCRIBE

### Requirement: 异步回调 external_event

系统 SHALL 在 Worker 完成 a2a_wait_mode=false 的 run 后构造 `a2a_result` external_event 消息，通过 inject run 机制注入 caller thread。

#### Scenario: 触发条件

- **WHEN** Worker 完成 run 且 caller_run_id IS NOT NULL 且 a2a_wait_mode=false
- **THEN** 构造 external_event 消息：
```
<external_event type="a2a_result">
  task_id: {run_id}
  agent_id: {own_agent_id}
  status: success|failed|cancelled
  result: {output_json}    (success)
  error: {error_message}   (failed)
  session_id: {a2a_session_id}
</external_event>
```

#### Scenario: inject run 写入

- **WHEN** 消息构造完成
- **THEN** 通过 caller_run_id 查 caller 的 thread_id 与 agent_id
- **AND** INSERT inject run:
  - thread_id = caller_thread_id
  - agent_id = caller_agent_id
  - priority = 10
  - metadata_json `{source: "a2a_callback", task_id, session_id}`
- **AND** caller Worker 抢到后 eino Resume 把 external_event 注入对话

#### Scenario: webhook_url 外部回调

- **WHEN** Worker 完成 run 且 caller_agent_id IS NULL 且 webhook_url 非空
- **THEN** Worker POST webhook_url body `{task_id, status, result?, error?}`
- **AND** 失败重试 3 次 + warning 日志（不重试无限）

### Requirement: A2A 监控指标

系统 SHALL 暴露 A2A 监控指标：

#### Scenario: 指标清单

- **WHEN** Gateway / Worker 启动
- **THEN** 注册指标：
  - `a2a_tasks_total{caller_agent, target_agent, wait_mode, status}` (Counter)
  - `a2a_task_duration_seconds{target_agent}` (Histogram)
  - `a2a_call_latency_seconds{wait_mode}` (Histogram)
  - `a2a_discover_calls_total{caller_agent}` (Counter)
  - `a2a_session_active` (Gauge)
- **AND** `caller_agent` / `target_agent` 用 agent_id（高基数，监控接受。若 Agent 数 > 1000 考虑下放到日志）

### Requirement: 错误码

系统 SHALL 在 A2A 子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** A2A API 错误
- **THEN** 错误码 ∈ 下列集合：
  - `agent_not_visible` (403)
  - `a2a_target_disabled` (403)
  - `a2a_target_not_found` (404)
  - `a2a_session_not_found` (404)
  - `a2a_timeout` (504)
  - `service_token_invalid` (401)
  - `service_token_expired` (401)
- **AND** 响应 body `{error, message, trace_id}`
