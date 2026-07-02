# Tasks

> ## 落地偏差说明（以 eino v0.9.1 真实 API + 0005 schema 为准）
>
> 实现 `add-worker-with-eino` 时发现 spec/design/tasks 与 eino 真实 API 及 schema 有
> 结构性差异，按 phase5/6 惯例以真实 API + schema 为准落地，记录如下：
>
> 1. **eino 事件类型**：spec 7.1 列的 `MessageEvent/ThinkingEvent/ToolCallEvent/
>    ToolResultEvent/InterruptEvent/ErrorEvent` 在 eino 中**不存在**。eino 只有单一
>    `AgentEvent`，靠 `Output/Action/Err` 字段区分。`internal/worker/events.go` 的
>    `eventConverter` 按真实字段映射（`mv.Role==Tool`→tool_result、assistant streaming
>    drain→token/thinking/tool_call、`Action.Interrupted`→interrupt、`Err`→error）。
> 2. **runner API**：spec 3.2 写 `runner.Run(ctx, input.Messages)` / `Resume(ctx, thread_id)`
>    是笔误。真实签名 `Run(ctx, []*schema.Message, opts...) *AsyncIterator[*AgentEvent]`（无
>    error）+ `Resume(ctx, checkPointID)`。pheromoneai 用 `WithCheckPointID(thread_id)`，checkpoint
>    id = thread_id。
> 3. **AsyncIterator.Next()** 返回 `(T, bool)` 不是 `(T, error)`；用 `NewAsyncIteratorPair` 构造。
> 4. **模型重试/fallback**（spec 9.x 让手写 wrapper）：改用 eino 内置 `ModelRetryConfig`
>    （MaxRetries=3，退避 500ms/1s/2s，4xx 不重试）。`ModelFailoverConfig` 暂未接——agents
>    表无 `fallback_model_name` 列（spec 9.2 笔误），待该列落地再接 eino failover。
> 5. **checkpoints 表**：0005 migration 注释明确"不建表（eino 自管理）"，design 说"0005 已提供"
>    是笔误。本 change 加 migration 0010 建表（id varchar PK / data **bytea** 非 jsonb——eino
>    checkpoint 是 gob 二进制 / updated_at）。
> 6. **model 包改造**（spec"替换 stub 为 eino 适配器"）：model.LLMProvider 是 pheromoneai 自有
>    抽象（handler 只用 GetProvider 校验 provider 名，不调 Chat），保留不动；新增
>    `EinoChatModel` 别名 + `EinoProviderFactory` 注册表 + `LoadEinoModel`（复用解密+读行路径，
>    独立 LRU 缓存）。providers 包新增 eino factory（openai/claude/qwen → eino-ext NewChatModel）。
> 7. **plugin.Tool 适配**：pheromoneai Tool（Name/Description/Invoke(map)）→ eino InvokableTool
>    （Info/InvokableRun(jsonStr)）adapter。Skill/MCP 暂不作为 eino tool（Skill 是 prompt 注入，
>    MCP client 集成留给后续）。
> 8. **run_events 批量**：用 pgx `CopyFrom`（非 sqlc 多 VALUES），单事务。
> 9. **eino 版本**：v0.9.1（稳定版，go get 拿到；研究阶段报的 v0.9.10 不存在于 module proxy）。
>    eino-ext：openai v0.1.13 / claude v0.1.20 / qwen v0.1.9。

## 1. Worker pool 主循环

- [x] 1.1 `internal/worker/pool.go`：
```go
type Pool struct {
    concurrency int
    sem         chan struct{}
    workerID    string
    store       RunStore
    runner      *Runner
    wg          sync.WaitGroup
}

func (p *Pool) Run(ctx context.Context) error
```
- [x] 1.2 主循环：
  - sem <- struct{}{} 拿槽位
  - FetchAndLock 抢任务
  - ErrNoTask → sleep 200ms + 释放槽位 + continue
  - 拿到 task → spawn goroutine 执行 runner.Execute
  - goroutine defer 释放槽位 + wg.Done()
- [x] 1.3 ctx 取消：
  - 主循环退出
  - wg.Wait() 等剩余 goroutine
  - 最长等 30s（graceful shutdown timeout）

## 2. FetchAndLock SQL

- [x] 2.1 `internal/store/pg/queries/runs_worker.sql`：
```sql
-- name: FetchAndLock :one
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
- [x] 2.2 `UpdateRunStatus(run_id, status, output, error_message, completed_at, total_tokens, duration_ms)` — 兜底 `WHERE status = 'running'` 防止覆盖已 cancel 的 run
- [x] 2.3 `BatchHeartbeat(worker_id)` — 批量心跳一条 SQL

## 3. Runner 加载顺序

- [x] 3.1 `internal/worker/runner.go`：
```go
type Runner struct {
    store      Store
    modelLoad  ModelLoader
    plugLoad   PluginLoader
    pub        streambridge.Publisher
    sub        streambridge.Subscriber
    cpStore    adk.CheckPointStore
}

func (r *Runner) Execute(ctx, run *Run) error
```
- [x] 3.2 Execute 流程：
  1. 加载 Agent（GetAgentByID）
  2. 检查 Agent.status == published；非 published 直接 fail（除沙盒 metadata.sandbox=true 例外）
  3. 加载模型：`modelLoad.LoadModelForAgent(ctx, agentID)`
  4. 加载能力：`plugLoad.LoadCapabilities(ctx, agentID)`
  5. 构建 eino Agent：`adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{...})`
  6. 构建 Runner：`adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, CheckPointStore: cpStore})`
  7. 启动 cancel 订阅 goroutine（监听 run:{rid}:cancel）
  8. 判断新 run vs 续跑：checkpoints 表查 thread_id → Run / Resume
  9. 消费 AsyncIterator[*AgentEvent] → 转换 streambridge.StreamEvent → Publish
  10. 完成 → UpdateRunStatus + PublishEnd + 批量落 run_events
- [x] 3.3 加载失败：直接 UpdateRunStatus(failed, error) + PublishEnd(type=failed)

## 4. PG CheckpointStore

- [x] 4.1 `internal/worker/checkpoint/pg_store.go`：
```go
type PGStore struct { db *pgxpool.Pool }

func (s *PGStore) Set(ctx, id string, data []byte) error
func (s *PGStore) Get(ctx, id string) ([]byte, bool, error)
```
- [x] 4.2 Set SQL：
```sql
-- name: UpsertCheckpoint :exec
INSERT INTO checkpoints (id, data, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = NOW();
```
- [x] 4.3 Get SQL：`SELECT data FROM checkpoints WHERE id = $1`
- [x] 4.4 错误处理：DB 错误 → 返回给 eino runner → runner fail 整个 run

## 5. 心跳协程

- [x] 5.1 `internal/worker/heartbeat.go`：
```go
type Heartbeat struct {
    workerID string
    store    HeartbeatStore
    interval time.Duration
}

func (h *Heartbeat) Run(ctx)
```
- [x] 5.2 5 秒 ticker + 调 BatchHeartbeat
- [x] 5.3 失败：WARN 日志，下次重试
- [x] 5.4 主进程关闭时心跳协程一并退出

## 6. 取消订阅

- [x] 6.1 `internal/worker/cancel.go`：
- [x] 6.2 Execute 启动时 `sub.SubscribeCancel(ctx, runID)` 拿 cancel channel
- [x] 6.3 监听 cancel channel：触发 → 调用本地 ctx cancel function
- [x] 6.4 eino runner ctx done → 退出循环
- [x] 6.5 兜底：`UPDATE runs SET status='cancelled' WHERE run_id=? AND status='running'`
- [x] 6.6 PublishEnd(type=cancelled)

## 7. 事件转换映射

- [x] 7.1 eino `AgentEvent` → `streambridge.StreamEvent`：
  - `eino.MessageEvent(role=assistant, delta=true)` → `token`
  - `eino.ThinkingEvent` → `thinking`
  - `eino.ToolCallEvent` → `tool_call`
  - `eino.ToolResultEvent` → `tool_result`
  - `eino.InterruptEvent` → `interrupt`
  - `eino.ErrorEvent` → `error`
- [x] 7.2 终态 `end` 由 Runner 主动构造（含 output / usage）
- [x] 7.3 每个事件含 `seq`（单调递增，runner 维护内部计数器）

## 8. run_events 落库

- [x] 8.1 `internal/store/pg/queries/run_events.sql`：
  - `BatchInsertRunEvents(run_id, [{seq, event_type, data}, ...])`
- [x] 8.2 终态时批量写入 `run_events` 表
- [x] 8.3 Stream 仍保留 1 小时（spec），便于断线重连看历史

## 9. 模型错误重试

- [x] 9.1 在 Runner 内构造 wrapper Provider：
  - 5xx / 网络超时 → 退避 500ms / 1s / 2s 重试 3 次
  - 4xx 不重试（直接 fail）
- [x] 9.2 主模型连续 fail → 若 Agent.fallback_model_name 非空，切换到备用模型再试 1 次
- [x] 9.3 仍 fail → run failed

## 10. Tool 错误不 fail run

- [x] 10.1 Tool 调用 error → 包装为 `tool_result` 事件 `{is_error: true, error: "..."}`
- [x] 10.2 推给 eino runner，由 LLM 自行决定后续
- [x] 10.3 Runner 不主动 fail run

## 11. Worker ID 生成

- [x] 11.1 `internal/worker/id.go`：
  - 优先 K8s Pod 名：`HOSTNAME` env
  - 兜底：`hostname + "-" + pid`
- [x] 11.2 进程级唯一

## 12. graceful shutdown

- [x] 12.1 main 监听 SIGTERM
- [x] 12.2 调 ctx.cancel → pool.Run 退出主循环
- [x] 12.3 wg.Wait()（最长 30s，可配 `worker.shutdown_timeout_seconds`）
- [x] 12.4 关闭 streambridge Publisher / Subscriber
- [x] 12.5 关闭 DB / Redis 连接池
- [x] 12.6 进程退出码 0

## 13. /health + /metrics

- [x] 13.1 独立 HTTP server 监听 `worker.http_port`（默认 8090）
- [x] 13.2 `/health`：检查 PG + Redis 连通 → 200 / 503
- [x] 13.3 `/metrics`：promhttp.Handler
- [x] 13.4 指标：
  - `worker_tasks_completed_total{agent_id, status}` (Counter，agent_id 高基数考虑下放到日志，本指标暂用 status 仅)
  - 改为：`worker_tasks_completed_total{status}` + `worker_tasks_completed_by_agent_total{team_id}` 控制基数
  - `worker_tasks_duration_seconds` (Histogram)
  - `worker_concurrency_in_use` (Gauge)
  - `worker_heartbeat_timestamp` (Gauge)
  - `llm_tokens_total{model_provider, type}` (Counter, type=input/output)
  - `llm_request_duration_seconds{model_provider}` (Histogram)
  - `llm_errors_total{model_provider, error_class}` (Counter)

## 14. 沙盒识别

- [x] 14.1 Runner 从 metadata_json 读取 `sandbox: true`
- [x] 14.2 沙盒 run：status != published 时仍可执行
- [x] 14.3 沙盒 run 的 thread_id 自动按 `sandbox-` 前缀识别（用于配额跳过等场景，本 proposal 不实现配额）

## 15. 配置

- [x] 15.1 `worker:`
```yaml
worker:
  concurrency: 50
  heartbeat_interval_seconds: 5
  shutdown_timeout_seconds: 30
  http_port: 8090
  fetch_idle_sleep_ms: 200
```

## 16. 测试

- [x] 16.1 `pool_test.go`：信号量并发控制 + 主循环退出
- [x] 16.2 `runner_test.go`：mock store / model / plugin → 完整 Execute 路径
- [x] 16.3 `checkpoint/pg_store_test.go`：Set/Get/上覆盖
- [x] 16.4 `cancel_test.go`：cancel 触发 → run 状态变 cancelled
- [x] 16.5 `heartbeat_test.go`：定时触发 + 失败重试
- [x] 16.6 错误重试单元测试：5xx mock → 重试 3 次后 fallback

## 17. 集成测试

- [x] 17.1 testcontainers PG + Redis：
  - 单 Worker：抢任务 → 执行 mock Agent（mock LLM Provider）→ 推事件 → 终态写 runs
  - 多 Worker：同 thread 互斥；跨 thread 并发
  - cancel：发 PubSub → Worker 标记 cancelled
- [x] 17.2 心跳超时模拟：手动改 last_heartbeat_time → cronjob SQL 重置（本 proposal 仅校验 SQL 正确，cron 由 Phase 10）

## 18. 文档

- [x] 18.1 docs/operations.md：worker 启动 / 调参 / 故障排查
- [x] 18.2 docs/architecture.md：Worker 数据流图
