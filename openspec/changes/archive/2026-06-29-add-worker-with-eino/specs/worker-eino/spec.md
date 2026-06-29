# Spec Delta: worker-eino

## ADDED Requirements

### Requirement: Worker Pool 信号量实现

系统 SHALL 在 `internal/worker/pool.go` 通过容量等于 `concurrency` 的 buffered channel 控制并发数，主循环通过信号量获取槽位后 spawn goroutine 抢任务。

#### Scenario: 信号量获取

- **WHEN** Pool 启动 concurrency=50
- **THEN** `sem = make(chan struct{}, 50)`
- **AND** 主循环 `sem <- struct{}{}` 获取槽位（阻塞至有槽位）
- **AND** 抢任务成功后 spawn goroutine 执行 Runner.Execute
- **AND** goroutine `defer func() { <-sem; wg.Done() }()`

#### Scenario: 空闲退避

- **WHEN** FetchAndLock 返回 ErrNoTask
- **THEN** 主循环释放槽位 (`<-sem`)
- **AND** Sleep `fetch_idle_sleep_ms`（默认 200ms）
- **AND** 继续循环

#### Scenario: graceful shutdown

- **WHEN** ctx.Done() 触发
- **THEN** 主循环 return
- **AND** `wg.Wait()` 等待所有 goroutine 完成
- **AND** 最长等 `shutdown_timeout_seconds`（默认 30s）

### Requirement: FetchAndLock SQL 实现

系统 SHALL 提供 `FetchAndLock(ctx, workerID) (Run, error)` 通过单条 SQL 实现 thread 级互斥的原子抢任务。

#### Scenario: SQL 内容

- **WHEN** `FetchAndLock` 被调用
- **THEN** 执行以下单条 SQL：
```sql
WITH next_task AS (
    SELECT run_id FROM runs
    WHERE status = 'pending'
      AND NOT EXISTS (
          SELECT 1 FROM runs AS r2
          WHERE r2.thread_id = runs.thread_id
            AND r2.status = 'running'
      )
    ORDER BY priority DESC, created_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE runs SET
    status = 'running',
    worker_id = $1,
    last_heartbeat_time = NOW(),
    started_at = NOW()
FROM next_task
WHERE runs.run_id = next_task.run_id
RETURNING runs.*;
```
- **AND** 无 pending 任务时返回 `pgx.ErrNoRows`，store 层包装为 `ErrNoTask`

#### Scenario: 同 thread 串行

- **WHEN** 同 thread_id 已有 status='running' 的 run
- **AND** 另有同 thread_id 的 pending run 等待
- **THEN** EXISTS 子查询命中，CTE next_task 为空，不抢

#### Scenario: 跨 thread 并发

- **WHEN** 不同 thread_id 各有 pending run
- **THEN** 多 Worker 副本同时调 FetchAndLock 各自抢一个
- **AND** 互不阻塞（SKIP LOCKED 跳过其他 Worker 锁的行）

### Requirement: Runner Execute 加载顺序

系统 SHALL 在 Runner.Execute 内按固定顺序加载：Agent → status 校验 → Model → Capabilities → eino Agent 构建 → cancel 订阅 → Run/Resume → 事件转发 → 终态更新。

#### Scenario: status 非 published 拒绝

- **WHEN** Worker 抢到 run 且 Agent.status ∈ {draft, disabled, archived}
- **AND** runs.metadata_json.sandbox ≠ true
- **THEN** 直接 UpdateRunStatus('failed', error_message="agent_not_published")
- **AND** PublishEnd(type=failed)
- **AND** 不构建 eino Agent

#### Scenario: 沙盒例外

- **WHEN** runs.metadata_json.sandbox = true
- **THEN** 跳过 status 校验
- **AND** draft / disabled Agent 也可执行（用于 Web 沙盒测试）

#### Scenario: Model 加载失败

- **WHEN** `model.LoadModelForAgent(ctx, agentID)` 返回 error（ErrModelNotFound / ErrModelDisabled / ErrProviderNotRegistered）
- **THEN** UpdateRunStatus('failed', error_message="model_unavailable: <reason>")
- **AND** PublishEnd(type=failed)

#### Scenario: Capabilities 加载失败

- **WHEN** `plugin.LoadCapabilities(ctx, agentID)` 返回 error
- **THEN** UpdateRunStatus('failed', error_message="capabilities_load_failed: <reason>")
- **AND** PublishEnd(type=failed)

#### Scenario: 新 run vs 续跑

- **WHEN** Runner 准备执行 eino runner
- **THEN** SELECT data FROM checkpoints WHERE id = thread_id
- **AND** 命中 → `runner.Resume(ctx, thread_id)`
- **AND** 未命中 → `runner.Run(ctx, input.Messages)`

### Requirement: PG CheckpointStore 实现

系统 SHALL 在 `internal/worker/checkpoint/pg_store.go` 实现 `adk.CheckPointStore` 接口，UPSERT 写 + SELECT 读，DB 错误透传给 eino runner。

#### Scenario: Set UPSERT

- **WHEN** eino 调用 `cpStore.Set(ctx, threadID, blob)`
- **THEN** 执行：
```sql
INSERT INTO checkpoints (id, data, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = NOW();
```

#### Scenario: Get 命中

- **WHEN** `cpStore.Get(ctx, threadID)`
- **AND** 行存在
- **THEN** 返回 `(data, true, nil)`

#### Scenario: Get 未命中

- **WHEN** 行不存在（pgx.ErrNoRows）
- **THEN** 返回 `(nil, false, nil)`
- **AND** 不视为错误

#### Scenario: DB 错误透传

- **WHEN** Set / Get 遇到非 ErrNoRows 的 PG 错误
- **THEN** 返回 `(nil, false, err)`
- **AND** eino runner 收到 error 后 fail 整个 run

### Requirement: 心跳协程

系统 SHALL 启动独立心跳协程，每 `heartbeat_interval_seconds`（默认 5s）批量更新该 Worker 所有 running run 的 `last_heartbeat_time`。

#### Scenario: 心跳 SQL

- **WHEN** 心跳 ticker 触发
- **THEN** 执行 `UPDATE runs SET last_heartbeat_time = NOW() WHERE worker_id = $1 AND status = 'running'`
- **AND** 单条 SQL 覆盖该 Worker 所有 running run

#### Scenario: 失败不中断主流程

- **WHEN** 心跳 UPDATE 失败（DB 抖动）
- **THEN** `slog.Warn("heartbeat_failed", err)`
- **AND** 下次 ticker 重试
- **AND** 不影响 worker pool 主循环

#### Scenario: 关闭时心跳停止

- **WHEN** ctx 取消
- **THEN** 心跳协程退出
- **AND** 不再发起 SQL

### Requirement: Cancel 订阅

系统 SHALL 在 Runner.Execute 启动时通过 `streambridge.Subscriber.SubscribeCancel(ctx, runID)` 订阅取消信号，收到后 cancel 本地 ctx 让 eino runner 立即退出。

#### Scenario: cancel 触发链

- **WHEN** Subscriber 接收到 `run:{runID}:cancel` 频道消息
- **THEN** SubscribeCancel 返回的 channel 写一个信号
- **AND** Runner 监听 goroutine cancel 本地 ctx
- **AND** eino runner 收到 ctx.Done() 后退出

#### Scenario: 状态防覆盖

- **WHEN** Worker 处理 cancel 后调用 UpdateRunStatus
- **THEN** 使用 `WHERE run_id=? AND status='running'`
- **AND** 若状态已被 Gateway 改为 cancelled（兜底写入），UPDATE 不影响 0 行，不报错
- **AND** 若 status 还是 running，更新为 cancelled

#### Scenario: PublishEnd cancelled

- **WHEN** run 因 cancel 退出
- **THEN** PublishEnd(type="cancelled", endData={...})
- **AND** SSE 客户端收到 end 帧后正常关闭

### Requirement: 事件类型映射

系统 SHALL 在 Runner 内将 eino AgentEvent 转换为 StreamBridge StreamEvent，事件类型严格按下表映射：

#### Scenario: 映射表

- **WHEN** Runner 消费 eino AsyncIterator
- **THEN** 按以下映射推 Stream：
  - `eino.MessageEvent (role=assistant, delta=true)` → `token`
  - `eino.ThinkingEvent` → `thinking`
  - `eino.ToolCallEvent` → `tool_call`
  - `eino.ToolResultEvent` → `tool_result`
  - `eino.InterruptEvent` → `interrupt`
  - `eino.ErrorEvent` → `error`

#### Scenario: 终态 end 由 Runner 构造

- **WHEN** eino AsyncIterator 关闭（正常结束）
- **THEN** Runner 主动构造 end 事件，内容含 `output / usage / duration_ms`
- **AND** 调 PublishEnd

#### Scenario: 单调递增 seq

- **WHEN** Runner 推每个事件
- **THEN** 内部 seq 计数器 +1（从 0 开始）
- **AND** 事件 payload 含 `seq` 字段（与 entry_id 解耦）

### Requirement: run_events 终态落库

系统 SHALL 在 run 进入终态时从 Redis Stream 读取所有事件批量 INSERT `run_events` 表，然后 XDEL 清理 Stream（保留 1 小时 TTL 备份）。

#### Scenario: 终态触发落库

- **WHEN** UpdateRunStatus 成功置为 {success, failed, cancelled, timeout}
- **THEN** Runner 读 Redis Stream `run:{runID}:stream` 全部条目
- **AND** 调 `store.BatchInsertRunEvents(runID, events)`

#### Scenario: 不删 Stream 立即

- **GIVEN** Stream TTL 1 小时
- **WHEN** run 终态后
- **THEN** Runner SHALL NOT 立即 XDEL Stream（保留给断线重连客户端最后机会）
- **AND** TTL 到期自动清理

#### Scenario: 批量 INSERT SQL

- **WHEN** BatchInsertRunEvents 被调用
- **THEN** 使用 `INSERT INTO run_events (run_id, seq, event_type, data, created_at) VALUES ($1, $2, $3, $4, NOW()), ($5, ...)` 多 VALUES
- **AND** 单事务

### Requirement: 模型重试与 fallback

系统 SHALL 在主模型遇到 5xx / 网络超时时退避重试 3 次，仍失败时切换到 `Agent.fallback_model_name`（若配置）再试 1 次。

#### Scenario: 5xx 退避重试

- **WHEN** LLM Provider Generate 返回 5xx 或网络错误
- **THEN** Runner 内 wrapper 按 500ms / 1s / 2s 退避重试，共 3 次

#### Scenario: 4xx 不重试

- **WHEN** Provider 返回 4xx（认证失败、参数错误）
- **THEN** 立即 fail run，不重试

#### Scenario: fallback 模型

- **WHEN** 主模型 3 次重试仍失败
- **AND** Agent.fallback_model_name 非空
- **THEN** Runner 重新 LoadModel 加载 fallback 模型
- **AND** 用 fallback 模型再试 1 次
- **AND** 仍失败则 UpdateRunStatus('failed', error_message="model_unavailable: primary and fallback exhausted")

#### Scenario: 无 fallback 直接 fail

- **WHEN** 主模型 fail 且 fallback_model_name 为空
- **THEN** 直接 fail run，error_message="model_unavailable: primary exhausted"

### Requirement: Tool 错误包装

系统 SHALL 将 Tool Invoke 错误包装为 `tool_result` 事件（is_error=true）传回 eino runner，不直接 fail run。

#### Scenario: Tool 错误包装

- **WHEN** Agent 调用 Tool A，Invoke 返回 error
- **THEN** Runner 构造 `ToolResultEvent{IsError: true, Content: err.Error()}` 推给 eino runner
- **AND** eino runner 继续执行（LLM 自行决定是否重试 / 切换 / 道歉）
- **AND** run 不立即 fail

### Requirement: Worker ID 生成

系统 SHALL 在启动期生成全局唯一 Worker ID，优先用 K8s Pod 名（HOSTNAME env），否则用 hostname-pid。

#### Scenario: K8s 环境

- **WHEN** Worker 启动且 `HOSTNAME` env 非空
- **THEN** workerID = HOSTNAME 值

#### Scenario: 本地或非 K8s

- **WHEN** HOSTNAME env 为空
- **THEN** workerID = `os.Hostname() + "-" + pid`

#### Scenario: 唯一性保证

- **GIVEN** K8s 不会同时调度同名 Pod
- **WHEN** 同一进程内复用 workerID
- **THEN** 整个 K8s 集群范围内唯一

### Requirement: Worker /health 与 /metrics

系统 SHALL 在独立端口（默认 8090）暴露 `/health` 与 `/metrics`，与业务逻辑隔离。

#### Scenario: /health 检查

- **WHEN** K8s liveness probe GET `/health`
- **THEN** Worker 检查 PG ping + Redis ping
- **AND** 都成功 → 200 `{"status": "ok"}`
- **AND** 任一失败 → 503 `{"status": "unhealthy", "checks": {...}}`

#### Scenario: /metrics 暴露

- **WHEN** Prometheus scrape `/metrics`
- **THEN** 返回包含以下 Counter / Histogram / Gauge 的标准 Prom 格式
- **AND** 指标清单：
  - `worker_tasks_completed_total{status}` (status ∈ success/failed/cancelled/timeout)
  - `worker_tasks_duration_seconds`
  - `worker_concurrency_in_use`
  - `worker_heartbeat_timestamp`
  - `llm_tokens_total{model_provider, type}` (type ∈ input/output)
  - `llm_request_duration_seconds{model_provider}`
  - `llm_errors_total{model_provider, error_class}`
- **AND** SHALL NOT 含 agent_id / run_id 标签（高基数）

### Requirement: graceful shutdown

系统 SHALL 在收到 SIGTERM 后停止抢新任务、等待运行中 goroutine 完成，最长等待 `shutdown_timeout_seconds`（默认 30s）。

#### Scenario: 关闭流程

- **WHEN** Worker 收到 SIGTERM
- **THEN** 依序：
  1. 关闭 HTTP /health 监听
  2. cancel 主 ctx → pool 主循环退出
  3. wg.Wait()（最长 30s）
  4. 关闭 streambridge Publisher（flush 剩余批次）
  5. 关闭 Subscriber 订阅
  6. 关闭 DB / Redis 连接池
  7. exit code 0

#### Scenario: 超时强制退出

- **WHEN** 30s 内仍有 goroutine 未结束
- **THEN** `slog.Warn("shutdown_timeout, forcing exit")`
- **AND** exit code 0（不算错误，由心跳超时 cronjob 重置运行中的 run）
