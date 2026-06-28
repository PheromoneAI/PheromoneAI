# worker-eino Specification

## Purpose

Worker 层是 agentmesh 的执行引擎：从 PostgreSQL `runs` 表抢任务、用 eino 框架运行 Agent、通过 PostgreSQL CheckpointStore 持久化状态、通过 Redis 推流执行事件、心跳保活。Worker 无状态、可水平扩展，与 Gateway 完全解耦。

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
- **AND** id 字段格式 `{thread_id}` 由 eino 决定，agentmesh 不解析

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
