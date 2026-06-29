# Spec Delta: async-callback

## ADDED Requirements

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
