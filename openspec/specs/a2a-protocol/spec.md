# a2a-protocol Specification

## Purpose

Agent 间发现与调用协议。平台上的 Agent 不是孤岛，可以：
- 通过 `discover_agents` 工具运行时发现其他 Agent（按 skill / keyword / mode 过滤）
- 通过 `a2a_call` 工具同步或异步调用其他 Agent
- 共享 A2A session 实现多轮迭代（共享 checkpoint）
- 异步调用完成后通过 `external_event` 回调通知主调方

可见性规则：private Agent 仅同 Team 可发现/调用，public Agent 全平台可见。

详细背景见 `docs/design/12-a2a-protocol.md` 和 `docs/requirements/04-a2a-scenarios.md`。
## Requirements
### Requirement: Agent Card

系统 SHALL 为每个 `published` 状态的 Agent 自动生成 Agent Card，存储在 `agents.agent_card` JSONB 字段，通过 `GET /agents/{agent_id}/.well-known/agent-card.json` 暴露。

#### Scenario: 发布时自动生成

- **WHEN** Agent 状态变为 `published`
- **THEN** 系统根据当前 Agent 配置（name、description、skills、capabilities）生成 Agent Card JSON
- **AND** 写入 `agents.agent_card` JSONB 字段
- **AND** 后续 Agent 配置更新时同步刷新 `agent_card`

#### Scenario: Agent Card 结构

- **WHEN** Agent Card 被构造
- **THEN** 字段包括：
  - `name`、`description`、`url`、`provider`
  - `visibility`（取自 `agents.visibility`）
  - `team_id`
  - `capabilities`: `{streaming: true, pushNotifications: false}`
  - `skills`: 数组，每项含 `name`/`description`/`inputModes`/`outputModes`
  - `defaultInputModes` / `defaultOutputModes`
  - `securitySchemes`: `{bearer, aksk}`
  - `protocolVersion`: `"0.3.0"`

#### Scenario: 公开端点

- **WHEN** 任意已登录用户调用 `GET /agents/{agent_id}/.well-known/agent-card.json`
- **THEN** 返回 Agent Card JSON
- **AND** 不返回 AK/SK、Token 等敏感凭证
- **AND** 访问权限按 visibility 控制：
  - public：任意 Team 已登录用户可访问
  - private：仅同 Team 成员可访问

---

### Requirement: discover_agents 工具

系统 SHALL 为每个 Agent 注入 `discover_agents` 工具，运行时按 skill / input_mode / output_mode / keyword 过滤可见的 Agent。

#### Scenario: 工具签名

- **WHEN** Agent 加载 ToolGroup
- **THEN** 注入 `discover_agents` 工具：
  - 参数 `skill?: string`、`input_mode?: string`、`output_mode?: string`、`keyword?: string`
  - 返回 Agent Card 列表

#### Scenario: 可见性查询

- **WHEN** Agent A（属于 Team T_A）调用 `discover_agents(skill="translation")`
- **THEN** 执行：
```sql
SELECT agent_id, name, description, agent_card
FROM agents
WHERE status = 'published'
  AND agent_id != $caller_agent_id
  AND deleted_at IS NULL
  AND (
    team_id = $caller_team_id
    OR visibility = 'public'
  )
  AND ($skill IS NULL
       OR agent_card->'skills' @> jsonb_build_array(jsonb_build_object('name', $skill)))
```
- **AND** 返回结果脱敏，不含 AK/SK 或 token hash

#### Scenario: keyword 模糊匹配

- **WHEN** 调用 `discover_agents(keyword="翻译")`
- **THEN** 在 `name` 和 `description` 字段做不区分大小写的 ILIKE 匹配

#### Scenario: 排除自己

- **WHEN** Agent A 调用 discover
- **THEN** 结果中 SHALL NOT 包含 Agent A 自身

---

### Requirement: a2a_call 工具

系统 SHALL 为每个 Agent 注入 `a2a_call` 工具，支持同步（wait=true，阻塞等待）和异步（wait=false，立即返回 task_id）两种模式。

#### Scenario: 工具签名

- **GIVEN** Agent 工具列表
- **THEN** `a2a_call` 接受参数：
  - `agent_id: string`（必填）
  - `message: A2AMessage`（必填，多模态 parts）
  - `session_id?: string`（None 新建 session，指定则复用）
  - `wait?: boolean`（默认 true）
  - `timeout_seconds?: number`（默认 300，仅 wait=true 生效）
  - `webhook_url?: string`（仅 wait=false 可用）

#### Scenario: A2A Message 格式

- **WHEN** 调用 `a2a_call`
- **THEN** message 字段遵循 Google A2A 多模态格式：
```json
{
  "role": "user",
  "parts": [
    {"type": "text", "text": "..."}
  ]
}
```

#### Scenario: 同步调用流程

- **WHEN** Agent A 调用 `a2a_call(agent_id=B, message=..., session_id="trans-001", wait=true)`
- **THEN** `a2a_call` 工具内部依序：
  1. 解析 caller agent service token 中的 `caller_agent_id`
  2. POST `/a2a/tasks/send` 到 Gateway，body 含 message、session_id、caller_run_id（当前 Worker 持有的 run_id）
  3. Gateway 鉴权 + INSERT `runs` 行（详见 §"runs 表 A2A 字段"）
  4. 工具内部等待：先查一次 `runs.status`，若仍 running 则订阅 Redis Pub/Sub `run:{rid}:status`
  5. 收到 success 信号后 SELECT 最终结果，返回给 Agent
  6. 超时 → 调 cancel API，抛 `A2ATimeoutError`

#### Scenario: 异步调用流程

- **WHEN** Agent A 调用 `a2a_call(agent_id=B, ..., wait=false)`
- **THEN** 工具内部：
  1. POST `/a2a/tasks/send`
  2. Gateway INSERT runs 行，`a2a_wait_mode=false`
  3. 立即返回 `{task_id, status: "pending"}` 给 Agent
- **AND** Agent B 完成后通过 external_event 通知调用方 Agent A（见下条 Requirement）

---

### Requirement: A2A Session 与 Checkpoint

系统 SHALL 用 `runs.a2a_session_id` 标识 A2A 会话，同 session 的多次调用共享 thread_id，eino Checkpoint 自动持久化状态。

#### Scenario: 新建 session

- **WHEN** Agent A 调用 `a2a_call(..., session_id=None)`
- **THEN** Gateway 生成 `session_id = a2a-session-{12位随机串}`
- **AND** INSERT runs 行，`thread_id = a2a_session_id`，`a2a_session_id = a2a_session_id`

#### Scenario: 复用 session

- **WHEN** Agent A 第二次调用 `a2a_call(..., session_id="trans-001")` 且该 session 已存在
- **THEN** Gateway 复用相同 `thread_id`
- **AND** Worker 通过 `runner.Resume(ctx, thread_id)` 加载之前的 checkpoint
- **AND** Agent B 看到上次的完整对话历史

#### Scenario: Session 清理

- **WHEN** CronJob 每日运行
- **THEN** 查询 30 天未更新的 A2A session：
```sql
SELECT DISTINCT thread_id FROM runs
WHERE metadata_json->>'a2a_task' = 'true'
  AND thread_id LIKE 'a2a-session-%'
  AND updated_at < NOW() - INTERVAL '30 days'
```
- **AND** 对每个 thread_id 调 `CheckPointStore.Delete(ctx, threadID)`
- **AND** session 清理后再次调 `a2a_call(session_id=旧值)` 等同新建

---

### Requirement: runs 表 A2A 字段

系统 SHALL 在 `runs` 表通过以下字段记录 A2A 调用链，DDL 见 `docs/design/08-database-schema.md § 8.4.1`。

| 字段 | 用途 |
|------|------|
| `caller_agent_id` | 哪个 Agent 发起的调用（null = 用户直接调用） |
| `caller_run_id` | 调用方 Worker 持有的 run_id（异步回调路由用） |
| `a2a_session_id` | A2A session 标识 |
| `a2a_wait_mode` | true=同步，false=异步 |

`metadata_json` 中冗余 `"a2a_task": true` 标记，便于过滤查询。

#### Scenario: 写入 caller 信息

- **WHEN** Gateway 处理 `/a2a/tasks/send`
- **THEN** INSERT runs 时填充 4 个 A2A 字段 + `metadata_json.a2a_task=true`

#### Scenario: 查询调用链

- **WHEN** 查询 Agent 间调用关系（如 monitoring）
- **THEN** 使用 `caller_agent_id IS NOT NULL` 过滤 A2A 类型 run
- **AND** JOIN `agents` 表得到调用方/被调方信息

---

### Requirement: 异步回调通过 external_event

系统 SHALL 在 wait=false 模式下，Agent B 完成后通过 external_event 机制通知 Agent A，复用 `async-callback` spec 的 inject run 流程。

#### Scenario: Worker 完成异步 A2A run 后回调

- **WHEN** Worker 完成一个 `a2a_wait_mode=false` 的 run（status='success'）
- **THEN** 检查 `caller_run_id` 是否存在
- **AND** 存在则构造 external_event 消息：
```
<external_event type="a2a_result">
  task_id: {own_run_id}
  agent_id: {own_assistant_id}
  result: {output}
  session_id: {a2a_session_id}
</external_event>
```
- **AND** INSERT 一条新 inject run 到调用方所在 thread，thread_id = caller 的 thread_id
- **AND** 调用方 Worker 抢到 inject run 后注入消息让 Agent A 继续推理

#### Scenario: 异步失败也通知

- **WHEN** 异步 run 失败（status='failed'）或被取消
- **THEN** 构造 `<external_event type="a2a_result">` 同样附带 `error` 字段
- **AND** 推送给调用方，让 Agent A 能据此调整策略

---

### Requirement: Gateway A2A 端点

系统 SHALL 提供统一 A2A 端点路由，支持内部 Agent 间调用和外部系统调用。

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/agents/{agent_id}/.well-known/agent-card.json` | Agent Card 公开端点 |
| `GET` | `/a2a/agents` | A2A 全平台 Agent 列表（按可见性过滤） |
| `POST` | `/a2a/tasks/send` | 创建 A2A 任务（内部 service token 或外部 AK/SK） |
| `POST` | `/a2a/tasks/get` | 查询任务状态 |
| `POST` | `/a2a/tasks/cancel` | 取消任务 |

#### Scenario: tasks/send

- **WHEN** 收到 POST `/a2a/tasks/send`，body 含 `agent_id`、`message`、`session_id?`、`wait_mode`、`webhook_url?`
- **THEN** Gateway：
  1. 认证：内部走 service token，外部走 AK/SK 或 Bearer
  2. 解析 caller 身份（service token 中的 caller_agent_id；外部调用 caller_agent_id=null）
  3. 校验目标 Agent status=published、可见性允许
  4. INSERT runs，填充 a2a 字段，status=pending
  5. 返回 `{task_id, status: "pending", session_id}`

#### Scenario: tasks/get

- **WHEN** POST `/a2a/tasks/get` body `{task_id}`
- **THEN** SELECT runs，返回 `{task_id, status, agent_id}` + status=success 时附 `result`，failed 时附 `error`

#### Scenario: tasks/cancel

- **WHEN** POST `/a2a/tasks/cancel` body `{task_id, action?}`
- **THEN** 复用 `async-callback` spec 的取消机制：UPDATE status='interrupted' + XADD cancel
- **AND** 终态返回 409

---

### Requirement: 安全与鉴权

系统 SHALL 在 A2A 调用前校验调用方权限与目标 Agent 可见性。

#### Scenario: 内部 service token

- **WHEN** Worker 在执行 Agent A 时，通过 `a2a_call` 工具调用 Agent B
- **THEN** 工具内部使用 Agent A 的 service token（由 Worker 启动时由 Gateway 颁发，含 `agent_id` + `team_id`）
- **AND** Gateway 验证 service token 后允许调用

#### Scenario: 私有 Agent 跨 Team 拒绝

- **WHEN** Agent A（Team T1）调用 Agent B（Team T2，visibility=private）
- **THEN** Gateway 检查 `agent_id != caller_team_id` AND `visibility != 'public'`
- **AND** 返回 403 Forbidden，错误码 `agent_not_visible`

#### Scenario: 外部 AK/SK 调用 A2A 端点

- **WHEN** 外部系统使用某 Agent 的 AK/SK 签名调用 `/a2a/tasks/send`
- **THEN** Gateway 通过 HMAC 验签后 caller 身份记为该 Agent
- **AND** 后续 caller_agent_id 写入 runs

---

### Requirement: 同步等待实现

系统 SHALL 为同步 a2a_call 提供基于 Redis Pub/Sub 的高效等待实现，避免轮询 DB。

#### Scenario: 订阅频道

- **WHEN** `a2a_call(wait=true)` 内部等待
- **THEN** 工具：
  1. 先查 `runs.status`，已终态则直接返回
  2. 否则 SUBSCRIBE `run:{rid}:status`
  3. 等到收到 status 变更消息（success/failed/cancelled）
  4. 再 SELECT 拿最终结果
- **AND** ctx 超时 → UNSUBSCRIBE 并抛 `A2ATimeoutError`

#### Scenario: Worker 终态时发布

- **WHEN** Worker 把 run 改为 success/failed/cancelled
- **THEN** SHALL 同时 `PUBLISH run:{rid}:status "<status>"`
- **AND** Redis Pub/Sub 唤醒所有 a2a_call 等待者

---

### Requirement: A2A 工具与 task/subagent 工具共存

系统 SHALL 同时提供 `task`（已有 subagent 通用执行器）、`a2a_call`（独立 Agent 间调用）、`discover_agents`（运行时发现），三者职责区分明确。

| | `task` (Subagent) | `a2a_call` (A2A) |
|---|---|---|
| 调用对象 | 无状态通用执行器 | 有身份的独立 Agent |
| 记忆 | 无 | 有 (独立 memory + session checkpoint) |
| 能力 | 继承主 Agent 工具 | 自配 tools/skills/MCP |
| 生命周期 | run 结束销毁 | draft/published/disabled |
| 发现方式 | 预配置 subagents | 运行时 Agent Card discover |

#### Scenario: 工具列表注入

- **WHEN** Worker 加载 Agent 工具列表
- **AND** Agent 的 `subagent_enabled=true`
- **THEN** 注入 `task` 工具（子代理）
- **AND** 同时注入 `a2a_call` 和 `discover_agents` 工具

#### Scenario: Agent SOUL 中应明确两者用法

- **GIVEN** 平台提供默认 SOUL 提示片段
- **THEN** SHALL 包含：
  - 「用 `task` 当你能自己完成只是要并行/隔离」
  - 「用 `a2a_call` 当你需要别人的专业能力（如翻译/审核）」

---

### Requirement: 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `a2a_tasks_total` | Counter | caller_agent, target_agent, wait_mode, status | A2A 调用计数 |
| `a2a_task_duration_seconds` | Histogram | target_agent | A2A run 执行时长 |
| `a2a_call_latency_seconds` | Histogram | wait_mode | 调用方等待时长（含同步轮询/订阅） |
| `a2a_discover_calls_total` | Counter | caller_agent | discover_agents 调用次数 |
| `a2a_session_active` | Gauge | — | 当前活跃 A2A session 数 |

#### Scenario: 指标采集

- **WHEN** A2A 调用发起 / 完成 / discover 触发
- **THEN** 对应指标 SHALL 自增或观测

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

### Requirement: A2A Session GC CronJob

系统 SHALL 提供 `a2a_session_gc` cronjob 每日扫描 30 天未更新的 A2A session，清理对应 checkpoints 表行（runs 保留作为审计）。

#### Scenario: 候选扫描

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
SELECT DISTINCT thread_id
FROM runs
WHERE metadata_json->>'a2a_task' = 'true'
  AND thread_id LIKE 'a2a-session-%'
  AND updated_at < NOW() - INTERVAL '30 days'
LIMIT 1000;
```

#### Scenario: 清理 checkpoints

- **WHEN** 对每个 thread_id
- **THEN** DELETE FROM checkpoints WHERE id = $1
- **AND** metric `cronjob_a2a_sessions_cleared_total` += 1

#### Scenario: 不删 runs

- **GIVEN** runs 保留作为审计
- **WHEN** cronjob 清理 A2A session
- **THEN** SHALL NOT 删除 runs 表行
- **AND** runs 行由 agent_purge 在更长生命周期内清理

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"30 2 * * *"`（每日凌晨 2:30）

