# Tasks

## 1. Worker pool 主循环

- [ ] 1.1 `internal/worker/pool.go`：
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
- [ ] 1.2 主循环：
  - sem <- struct{}{} 拿槽位
  - FetchAndLock 抢任务
  - ErrNoTask → sleep 200ms + 释放槽位 + continue
  - 拿到 task → spawn goroutine 执行 runner.Execute
  - goroutine defer 释放槽位 + wg.Done()
- [ ] 1.3 ctx 取消：
  - 主循环退出
  - wg.Wait() 等剩余 goroutine
  - 最长等 30s（graceful shutdown timeout）

## 2. FetchAndLock SQL

- [ ] 2.1 `internal/store/pg/queries/runs_worker.sql`：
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
- [ ] 2.2 `UpdateRunStatus(run_id, status, output, error_message, completed_at, total_tokens, duration_ms)` — 兜底 `WHERE status = 'running'` 防止覆盖已 cancel 的 run
- [ ] 2.3 `BatchHeartbeat(worker_id)` — 批量心跳一条 SQL

## 3. Runner 加载顺序

- [ ] 3.1 `internal/worker/runner.go`：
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
- [ ] 3.2 Execute 流程：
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
- [ ] 3.3 加载失败：直接 UpdateRunStatus(failed, error) + PublishEnd(type=failed)

## 4. PG CheckpointStore

- [ ] 4.1 `internal/worker/checkpoint/pg_store.go`：
```go
type PGStore struct { db *pgxpool.Pool }

func (s *PGStore) Set(ctx, id string, data []byte) error
func (s *PGStore) Get(ctx, id string) ([]byte, bool, error)
```
- [ ] 4.2 Set SQL：
```sql
-- name: UpsertCheckpoint :exec
INSERT INTO checkpoints (id, data, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = NOW();
```
- [ ] 4.3 Get SQL：`SELECT data FROM checkpoints WHERE id = $1`
- [ ] 4.4 错误处理：DB 错误 → 返回给 eino runner → runner fail 整个 run

## 5. 心跳协程

- [ ] 5.1 `internal/worker/heartbeat.go`：
```go
type Heartbeat struct {
    workerID string
    store    HeartbeatStore
    interval time.Duration
}

func (h *Heartbeat) Run(ctx)
```
- [ ] 5.2 5 秒 ticker + 调 BatchHeartbeat
- [ ] 5.3 失败：WARN 日志，下次重试
- [ ] 5.4 主进程关闭时心跳协程一并退出

## 6. 取消订阅

- [ ] 6.1 `internal/worker/cancel.go`：
- [ ] 6.2 Execute 启动时 `sub.SubscribeCancel(ctx, runID)` 拿 cancel channel
- [ ] 6.3 监听 cancel channel：触发 → 调用本地 ctx cancel function
- [ ] 6.4 eino runner ctx done → 退出循环
- [ ] 6.5 兜底：`UPDATE runs SET status='cancelled' WHERE run_id=? AND status='running'`
- [ ] 6.6 PublishEnd(type=cancelled)

## 7. 事件转换映射

- [ ] 7.1 eino `AgentEvent` → `streambridge.StreamEvent`：
  - `eino.MessageEvent(role=assistant, delta=true)` → `token`
  - `eino.ThinkingEvent` → `thinking`
  - `eino.ToolCallEvent` → `tool_call`
  - `eino.ToolResultEvent` → `tool_result`
  - `eino.InterruptEvent` → `interrupt`
  - `eino.ErrorEvent` → `error`
- [ ] 7.2 终态 `end` 由 Runner 主动构造（含 output / usage）
- [ ] 7.3 每个事件含 `seq`（单调递增，runner 维护内部计数器）

## 8. run_events 落库

- [ ] 8.1 `internal/store/pg/queries/run_events.sql`：
  - `BatchInsertRunEvents(run_id, [{seq, event_type, data}, ...])`
- [ ] 8.2 终态时批量写入 `run_events` 表
- [ ] 8.3 Stream 仍保留 1 小时（spec），便于断线重连看历史

## 9. 模型错误重试

- [ ] 9.1 在 Runner 内构造 wrapper Provider：
  - 5xx / 网络超时 → 退避 500ms / 1s / 2s 重试 3 次
  - 4xx 不重试（直接 fail）
- [ ] 9.2 主模型连续 fail → 若 Agent.fallback_model_name 非空，切换到备用模型再试 1 次
- [ ] 9.3 仍 fail → run failed

## 10. Tool 错误不 fail run

- [ ] 10.1 Tool 调用 error → 包装为 `tool_result` 事件 `{is_error: true, error: "..."}`
- [ ] 10.2 推给 eino runner，由 LLM 自行决定后续
- [ ] 10.3 Runner 不主动 fail run

## 11. Worker ID 生成

- [ ] 11.1 `internal/worker/id.go`：
  - 优先 K8s Pod 名：`HOSTNAME` env
  - 兜底：`hostname + "-" + pid`
- [ ] 11.2 进程级唯一

## 12. graceful shutdown

- [ ] 12.1 main 监听 SIGTERM
- [ ] 12.2 调 ctx.cancel → pool.Run 退出主循环
- [ ] 12.3 wg.Wait()（最长 30s，可配 `worker.shutdown_timeout_seconds`）
- [ ] 12.4 关闭 streambridge Publisher / Subscriber
- [ ] 12.5 关闭 DB / Redis 连接池
- [ ] 12.6 进程退出码 0

## 13. /health + /metrics

- [ ] 13.1 独立 HTTP server 监听 `worker.http_port`（默认 8090）
- [ ] 13.2 `/health`：检查 PG + Redis 连通 → 200 / 503
- [ ] 13.3 `/metrics`：promhttp.Handler
- [ ] 13.4 指标：
  - `worker_tasks_completed_total{agent_id, status}` (Counter，agent_id 高基数考虑下放到日志，本指标暂用 status 仅)
  - 改为：`worker_tasks_completed_total{status}` + `worker_tasks_completed_by_agent_total{team_id}` 控制基数
  - `worker_tasks_duration_seconds` (Histogram)
  - `worker_concurrency_in_use` (Gauge)
  - `worker_heartbeat_timestamp` (Gauge)
  - `llm_tokens_total{model_provider, type}` (Counter, type=input/output)
  - `llm_request_duration_seconds{model_provider}` (Histogram)
  - `llm_errors_total{model_provider, error_class}` (Counter)

## 14. 沙盒识别

- [ ] 14.1 Runner 从 metadata_json 读取 `sandbox: true`
- [ ] 14.2 沙盒 run：status != published 时仍可执行
- [ ] 14.3 沙盒 run 的 thread_id 自动按 `sandbox-` 前缀识别（用于配额跳过等场景，本 proposal 不实现配额）

## 15. 配置

- [ ] 15.1 `worker:`
```yaml
worker:
  concurrency: 50
  heartbeat_interval_seconds: 5
  shutdown_timeout_seconds: 30
  http_port: 8090
  fetch_idle_sleep_ms: 200
```

## 16. 测试

- [ ] 16.1 `pool_test.go`：信号量并发控制 + 主循环退出
- [ ] 16.2 `runner_test.go`：mock store / model / plugin → 完整 Execute 路径
- [ ] 16.3 `checkpoint/pg_store_test.go`：Set/Get/上覆盖
- [ ] 16.4 `cancel_test.go`：cancel 触发 → run 状态变 cancelled
- [ ] 16.5 `heartbeat_test.go`：定时触发 + 失败重试
- [ ] 16.6 错误重试单元测试：5xx mock → 重试 3 次后 fallback

## 17. 集成测试

- [ ] 17.1 testcontainers PG + Redis：
  - 单 Worker：抢任务 → 执行 mock Agent（mock LLM Provider）→ 推事件 → 终态写 runs
  - 多 Worker：同 thread 互斥；跨 thread 并发
  - cancel：发 PubSub → Worker 标记 cancelled
- [ ] 17.2 心跳超时模拟：手动改 last_heartbeat_time → cronjob SQL 重置（本 proposal 仅校验 SQL 正确，cron 由 Phase 10）

## 18. 文档

- [ ] 18.1 docs/operations.md：worker 启动 / 调参 / 故障排查
- [ ] 18.2 docs/architecture.md：Worker 数据流图
