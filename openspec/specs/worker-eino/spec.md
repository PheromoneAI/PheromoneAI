# worker-eino Specification

## Purpose

Worker 层是 pheromoneai 的执行引擎：从 PostgreSQL `runs` 表抢任务、用 eino 框架运行 Agent、通过 PostgreSQL CheckpointStore 持久化状态、通过 Redis 推流执行事件、心跳保活。Worker 无状态、可水平扩展，与 Gateway 完全解耦。

详细背景见 `docs/design/05-worker-layer.md`。
## Requirements
### Requirement: Worker 进程结构

系统 SHALL 提供独立的 `cmd/worker/main.go` 入口，单个 Worker 进程通过 goroutine 池并发执行多个 run，默认并发 50-100，可通过配置 `worker.concurrency` 调整。

#### Scenario: 启动流程

- **WHEN** Worker 进程启动
- **THEN** 依序：
  1. 加载 `config.yaml`：DB 连接、Redis 地址、并发数、Worker ID
  2. 连接 PostgreSQL（pgxpool）、Redis
  3. 校验 `MODEL_ENCRYPTION_KEY` 和 `JWT_SECRET` 已配置（详见 `auth-oidc` / `model-management`）
  4. 注册 Tool Group（编译时静态注册）
  5. 启动 worker pool 主循环
  6. 启动心跳协程
  7. 启动 graceful shutdown 处理

#### Scenario: Worker ID 唯一

- **WHEN** Worker 启动
- **THEN** 通过 `hostname-{podname}-{pid}` 或 K8s Pod 名构造唯一 `worker_id`
- **AND** 同一 Worker ID 不应在两个进程并存（K8s 部署模型保证）

#### Scenario: 优雅退出

- **WHEN** Worker 收到 SIGTERM
- **THEN** 停止抢新任务（`worker pool` 退出主循环）
- **AND** 等待所有运行中的 goroutine 完成或上下文超时（默认 30s）
- **AND** 关闭 DB / Redis 连接池
- **AND** 进程退出码 0

---

### Requirement: Advisory Lock 抢任务

系统 SHALL 通过 PostgreSQL `Advisory Lock + SELECT FOR UPDATE SKIP LOCKED` 实现多 Worker 间原子抢任务，保证同一 `thread_id` 内同时最多 1 个 run 处于 running 状态。

#### Scenario: 抢任务 SQL

- **WHEN** Worker 调用 `RunStore.FetchAndLock(ctx, workerID)`
- **THEN** 执行：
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
- **AND** 在同一事务内提交

#### Scenario: 无任务时退避

- **WHEN** `FetchAndLock` 返回 `pgx.ErrNoRows`
- **THEN** Worker 函数返回 `store.ErrNoTask`
- **AND** 主循环 sleep 200ms 后再次尝试

#### Scenario: 同 thread 互斥

- **WHEN** 同一 `thread_id` 已有 run status='running'
- **AND** 出现新的 pending run（同 thread_id）
- **THEN** `FetchAndLock` 不会抢到该新 run，等待前一个完成

#### Scenario: 跨 thread 并发

- **WHEN** 两个 thread_id 各有一个 pending run
- **THEN** 两个 Worker 副本可同时各抢一个
- **AND** 互不干扰

#### Scenario: 优先级

- **WHEN** 多个 pending run 等待
- **THEN** `priority DESC, created_at ASC` 排序，高优先级先抢

---

### Requirement: Worker Pool 主循环

系统 SHALL 用信号量（带缓冲 channel）控制并发，主循环获取槽位后启动 goroutine 抢任务，goroutine 结束释放槽位。

```go
type Pool struct {
    concurrency int
    sem         chan struct{}
    workerID    string
    store       store.RunStore
    runner      *Runner
}

func (p *Pool) Run(ctx context.Context) error
```

#### Scenario: 并发控制

- **WHEN** Pool 启动且 `concurrency=50`
- **THEN** `sem` 为容量 50 的 buffered channel
- **AND** 主循环每次 `sem <- struct{}{}` 拿槽位，spawn goroutine
- **AND** goroutine `defer` 释放 `<-p.sem`

#### Scenario: 主循环退出

- **WHEN** ctx 被取消
- **THEN** 主循环 `return ctx.Err()`
- **AND** 已启动的 goroutine 继续执行，主流程通过 wait group 等待

---

### Requirement: run 状态机

系统 SHALL 维护 run 状态机 `pending → running → success / failed / cancelled / timeout`，状态字段持久化在 `runs.status`。

```
PENDING ──┬── Worker 抢到 ──► RUNNING ──┬── 正常完成 ──► SUCCESS
          │                              ├── 心跳超时 ──► TIMEOUT (CronJob 重置回 PENDING)
          │                              ├── 取消 ──────► CANCELLED
          │                              └── 不可恢复错误 ► FAILED
          │
          └── 直接 cancel ──► CANCELLED
```

#### Scenario: 抢到任务

- **WHEN** Worker `FetchAndLock` 成功
- **THEN** runs 行原子更新 `status='running'`, `worker_id`, `last_heartbeat_time`, `started_at`

#### Scenario: 正常完成

- **WHEN** eino runner 执行完毕
- **THEN** Worker UPDATE `runs SET status='success', output=..., total_tokens=..., duration_ms=..., completed_at=NOW() WHERE run_id=?`
- **AND** 发布 Redis Stream `end` 事件

#### Scenario: 执行错误

- **WHEN** eino runner 返回不可恢复错误（如模型 API 4xx、tool 调用失败超过重试）
- **THEN** Worker UPDATE status='failed', error_message=...
- **AND** 发布 Redis Stream `error` 事件

#### Scenario: HITL 中断

- **WHEN** eino runner 收到 `interrupt`（需要审批）
- **THEN** Worker 不立即更新 status；保持 running
- **AND** 在 `run_approvals` 表插入审批记录
- **AND** 发布 Redis Stream `interrupt` 事件
- **AND** 等待 `POST /api/runs/{rid}/resume` 后通过 `runner.Resume` 继续

---

### Requirement: eino Agent 加载与执行

系统 SHALL 在 Worker 抢到任务后按以下步骤构建 eino Agent 并执行：

1. 加载 Agent 配置：查 `agents` 表得到 `model_name`、`tool_groups`、`thinking_enabled`、`reasoning_effort`、`soul`、`extra_config`
2. 加载模型：用 `agents.model_name` 查 `team_models`，解密 `api_key_encrypted`，按 `provider` 实例化对应 Provider（同时实现 `model.BaseChatModel`）
3. 加载工具/Skill/MCP：调用 `plugin.LoadCapabilities(ctx, agentID)`，得到 Tool 列表、SkillBackend、MCP 客户端
4. 构建 Agent：`adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Model: model, Instruction: soul, ToolsConfig: ...})`
5. 构建 Runner：`adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, CheckPointStore: pgStore})`
6. 执行：新 run 用 `runner.Run(ctx, input.Messages)`，续跑（thread_id 已有 checkpoint）用 `runner.Resume(ctx, run.ThreadID)`
7. 消费 `AsyncIterator[*AgentEvent]`，转 `streambridge` 推 Redis Stream
8. 完成后更新 `runs` 状态

#### Scenario: 区分新 run vs 续跑

- **WHEN** Worker 抢到 run
- **THEN** 查询 `checkpoints` 表是否存在 `thread_id` 对应的 checkpoint
- **AND** 存在则调 `runner.Resume(ctx, thread_id)`
- **AND** 不存在则调 `runner.Run(ctx, input.Messages)`

#### Scenario: 加载失败处理

- **WHEN** 任一加载步骤失败（模型禁用、Skill 缺失、MCP 不可达）
- **THEN** 不进入 eino 执行
- **AND** 直接更新 `runs.status='failed'`，`error_message` 描述具体原因
- **AND** 发布 Redis Stream `error` 事件

---

### Requirement: PostgreSQL CheckpointStore

系统 SHALL 实现 `adk.CheckPointStore` 接口，将 eino 状态持久化到 PostgreSQL `checkpoints` 表（eino 管理结构）。

```go
type CheckPointStore interface {
    Get(ctx context.Context, id string) ([]byte, bool, error)
    Set(ctx context.Context, id string, data []byte) error
}
```

#### Scenario: Set 写入

- **WHEN** eino runner 调用 `cpStore.Set(ctx, threadID, blob)`
- **THEN** UPSERT INTO `checkpoints (id, data, updated_at) VALUES (...) ON CONFLICT (id) DO UPDATE SET data=EXCLUDED.data, updated_at=NOW()`
- **AND** id 字段格式 `{thread_id}` 由 eino 决定，pheromoneai 不解析

#### Scenario: Get 读取

- **WHEN** runner 调用 `cpStore.Get(ctx, threadID)`
- **THEN** SELECT data FROM `checkpoints` WHERE `id = ?`
- **AND** 命中返回 `(data, true, nil)`，未命中返回 `(nil, false, nil)`

#### Scenario: 异常返回

- **WHEN** 数据库错误
- **THEN** 返回 `(nil, false, err)`，eino 收到后 fail run

---

### Requirement: 心跳机制

系统 SHALL 让每个 Worker 进程启动一个心跳协程，每 5 秒批量更新该 Worker 所有 running run 的 `last_heartbeat_time = NOW()`。

#### Scenario: 心跳 SQL

- **WHEN** 心跳协程触发
- **THEN** 执行：
```sql
UPDATE runs
SET last_heartbeat_time = NOW()
WHERE worker_id = $1 AND status = 'running'
```
- **AND** 一条 SQL 批量更新所有该 Worker 的 running run

#### Scenario: 心跳协程异常不影响主流程

- **WHEN** 心跳协程因 DB 抖动失败一次
- **THEN** 记录 WARN 日志，下次重试
- **AND** 不中断 worker pool 主循环

---

### Requirement: 超时巡检 CronJob

系统 SHALL 通过 K8s CronJob（或周期性 Worker 自巡检）每分钟扫描超时 run，将其重置为 `pending` 让其他 Worker 重新抢。

#### Scenario: 超时定义

- **WHEN** run 处于 running 且 `last_heartbeat_time < NOW() - INTERVAL '30 seconds'`
- **THEN** 视为 Worker 已死（30s 心跳超时阈值，可配 `worker.heartbeat_timeout_seconds`）

#### Scenario: 重置 SQL

- **WHEN** CronJob 检测到超时 run
- **THEN** 执行：
```sql
UPDATE runs
SET status = 'pending', worker_id = NULL, last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - INTERVAL '30 seconds'
```
- **AND** 这些 run 重新进入 pending 队列，被其他 Worker 抢到后通过 `runner.Resume` 续跑（依赖 CheckpointStore）

---

### Requirement: Run 事件推流

系统 SHALL 在 eino runner 执行期间将事件通过 `streambridge` 接口推送到 Redis，详细推流契约见 `redis-streambridge` spec。

#### Scenario: 事件类型

- **WHEN** Worker 消费 eino `AsyncIterator[*AgentEvent]`
- **THEN** 按以下事件类型转换并推送：
  - LLM token → `token`
  - 思考过程 → `thinking`
  - 工具调用 → `tool_call`
  - 工具结果 → `tool_result`
  - HITL 中断 → `interrupt`
  - 错误 → `error`
  - 完成 → `end`
- **AND** 每个事件携带 `run_id`、`seq`（单调递增）

#### Scenario: 事件入库审计

- **WHEN** run 进入终态（success / failed / cancelled）
- **THEN** Worker 将 Redis Stream 中该 run 的所有事件批量落到 `run_events` 表
- **AND** 然后清理 Redis Stream key（XDEL）

---

### Requirement: 取消机制

系统 SHALL 支持外部请求取消 running run，详细契约见 `async-callback` spec 的 cancel 部分。本 spec 仅描述 Worker 端的响应。

#### Scenario: 收到取消信号

- **WHEN** Worker 通过 Redis Pub/Sub 频道 `run:{rid}:cancel` 收到取消通知
- **AND** 该 run 当前由本 Worker 持有
- **THEN** Worker 调用本地 ctx 的 cancel 函数
- **AND** eino runner 收到 ctx.Done() 后退出
- **AND** Worker UPDATE status='cancelled', completed_at=NOW()
- **AND** 发布 Redis Stream `end` 事件（type=cancelled）

---

### Requirement: 错误处理与重试

系统 SHALL 区分可重试错误和不可恢复错误，提供 Agent 级 fallback 模型支持。

#### Scenario: 模型 5xx 错误重试

- **WHEN** LLM Provider 返回 5xx / 网络超时
- **THEN** Worker 内置指数退避重试 3 次（500ms / 1s / 2s）
- **AND** 仍失败则按"主模型连续失败 N 次"逻辑判断
- **AND** 若 Agent 配置了 `fallback_model_name` 则切换到备用模型重试一次
- **AND** 仍失败则 status='failed'

#### Scenario: Tool 调用错误不直接 fail run

- **WHEN** Agent 调用某个 Tool 抛出错误
- **THEN** Worker 将错误内容封装为 `tool_result` 事件（is_error=true）返回给 eino runner
- **AND** runner 决定是否继续（让 LLM 自己处理工具错误）
- **AND** 不直接置 run 为 failed

#### Scenario: 不可恢复错误

- **WHEN** 出现以下情况则直接 fail：
  - 模型配置不可用（被禁用、密钥无效）
  - Skill 内容损坏或下载失败
  - Agent status 在执行期间变为 disabled
  - PG / Redis 连接长时间断开

---

### Requirement: 工程结构约定

系统 SHALL 按以下模块组织 Worker 代码：

```
internal/worker/
├── pool.go          # Worker pool 主循环
├── runner.go        # eino Agent 加载与执行
├── heartbeat.go     # 心跳协程
├── cancel.go        # Redis 订阅取消信号
└── checkpoint/      # CheckpointStore 实现
    └── pg_store.go
```

#### Scenario: 解耦原则

- **GIVEN** Worker 包
- **THEN** SHALL 只通过 `store` 包（数据访问）和 `streambridge` 包（事件推流）与外部交互
- **AND** SHALL NOT 直接构造 HTTP 请求或处理 SSE 连接（这些属于 Gateway 职责）
- **AND** SHALL NOT 解析 JWT 或做用户认证（信任 `runs` 表中已经过 Gateway 鉴权的数据）

---

### Requirement: Worker 健康检查与监控

系统 SHALL 暴露 `/health` 端点用于 K8s liveness/readiness probe，并通过 `/metrics` 提供 Prometheus 指标。详细指标见 `docs/design/14-monitoring-logging.md`。

#### Scenario: 健康检查端点

- **WHEN** K8s 调用 `GET /health`
- **THEN** 返回 200 if DB + Redis 连接正常
- **AND** 返回 503 if 任一依赖不可用

#### Scenario: 关键指标

- **GIVEN** Worker 运行时
- **THEN** 暴露以下 Prometheus 指标：
  - `worker_tasks_completed_total{agent_id, status}` (Counter)
  - `worker_tasks_duration_seconds{agent_id}` (Histogram)
  - `worker_concurrency_in_use` (Gauge，当前并发数)
  - `worker_heartbeat_timestamp` (Gauge，最后心跳)
  - `llm_tokens_total{model, agent_id, type}` (Counter，input/output)
  - `llm_request_duration_seconds{model}` (Histogram)
  - `llm_errors_total{model, error_type}` (Counter)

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

### Requirement: /metrics 端点装配

系统 SHALL 在 Worker 独立 HTTP server（默认 8090）注册 promhttp 处理器暴露 `/metrics` 端点，所有前述 proposal 定义的指标在此端点统一暴露。

#### Scenario: 端点路径

- **WHEN** Worker 启动
- **THEN** 在 `:8090/metrics` 提供 `promhttp.HandlerFor(metrics.DefaultRegistry, promhttp.HandlerOpts{})`
- **AND** 与 `/health` 共享 HTTP server

#### Scenario: 指标内容

- **WHEN** Prometheus scrape `/metrics`
- **THEN** 返回包含 Worker 指标：
  - worker_tasks_completed_total
  - worker_tasks_duration_seconds
  - worker_concurrency_in_use
  - worker_heartbeat_timestamp
  - llm_tokens_total
  - llm_request_duration_seconds
  - llm_errors_total
  - streambridge_*（Publisher）
  - memory_*（如 memory subsystem 在 Worker 内运行）
  - cancel_via_*（如 cancel handler 在 Worker 内）

#### Scenario: 不鉴权

- **WHEN** 任何 source 访问 :8090/metrics
- **THEN** SHALL NOT 要求 JWT / Bearer
- **AND** 通过 NetworkPolicy 限制仅 Prometheus 命名空间可访问

### Requirement: Worker 心跳超时巡检 CronJob 实现

系统 SHALL 提供 `worker_heartbeat_timeout` cronjob 每分钟扫描 running 状态超时 30 秒的 run 重置为 pending，确保失联 Worker 持有的任务能被其他 Worker 接管。

#### Scenario: 扫描 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
UPDATE runs
SET status = 'pending', worker_id = NULL, last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - INTERVAL '30 seconds'
RETURNING run_id;
```
- **AND** 影响行数计入 metric `cronjob_runs_reset_total`

#### Scenario: 不重置 interrupted 状态

- **WHEN** run.status = 'interrupted'（用户已 cancel）
- **THEN** SHALL NOT 重置
- **AND** 等 Worker 兜底心跳通道完成 cancel 处理

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.worker_heartbeat_timeout_seconds` 设为 60
- **THEN** SQL `INTERVAL` 替换为 '60 seconds'

#### Scenario: Advisory Lock 防并发

- **WHEN** 多 cronjob 副本同时启动
- **THEN** 仅一个能拿到 `pg_try_advisory_lock(1001)` 跑任务
- **AND** 其他 instance 立即 exit 0 + metric `cronjob_runs_total{task=worker_heartbeat_timeout, status=skipped}` +1

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"* * * * *"`（每分钟）
- **AND** concurrencyPolicy=Forbid

### Requirement: CronJob Leader Election 通用模式

系统 SHALL 通过 `WithAdvisoryLock(ctx, db, lockID, fn)` helper 实现单实例运行保证，每任务一个固定 lockID。

#### Scenario: helper 签名

- **GIVEN** `internal/cronjobs/leader.go`
- **THEN** 提供：
```go
func WithAdvisoryLock(ctx, db, lockID int64, fn func() error) error
```

#### Scenario: 拿锁成功

- **WHEN** `pg_try_advisory_lock(lockID)` 返回 true
- **THEN** 执行 fn
- **AND** fn 完成后调 `pg_advisory_unlock(lockID)`
- **AND** 返回 fn 的 error

#### Scenario: 拿锁失败

- **WHEN** 返回 false（已被别 instance 持有）
- **THEN** WithAdvisoryLock 立即返回 nil
- **AND** 调用方 main exit 0

