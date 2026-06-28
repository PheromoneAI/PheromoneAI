# Change: Worker eino 执行引擎

## Why

`worker-eino` spec 定义了 Worker 进程结构、Advisory Lock 抢任务、状态机、eino runner 加载、PG CheckpointStore、心跳、超时巡检、事件推流、取消等完整契约。

本 proposal 把它们组装成可运行的 Worker 进程：

1. Worker pool 主循环 + 信号量并发控制
2. Advisory Lock 抢任务 SQL（带 thread 级互斥）
3. eino Agent 加载（联动 model-management / plugin-registry）
4. 自实现 PG CheckpointStore
5. 心跳协程 + 取消订阅
6. 事件推流（联动 add-streambridge-redis 的 Publisher）
7. run_events 表落库审计（终态时批量）
8. /health + /metrics

完成本 proposal 后，**Phase 6 的最后一个 proposal `add-gateway-sse-and-sandbox`** 接管 SSE 出口；至此沙盒可端到端跑通"第一个 Agent 对话"。

## What Changes

- 新增 `internal/worker/pool.go`：信号量 + goroutine 池
- 新增 `internal/worker/runner.go`：抢任务后构建 eino Agent + 执行 + 事件转换 + 状态更新
- 新增 `internal/worker/heartbeat.go`：5 秒心跳
- 新增 `internal/worker/cancel.go`：订阅 `run:{rid}:cancel` 频道
- 新增 `internal/worker/checkpoint/pg_store.go`：实现 `adk.CheckPointStore`
- 新增 `internal/store/pg/queries/runs_worker.sql`：FetchAndLock / UpdateStatus / Heartbeat / 兜底 UPDATE
- 新增 `internal/store/pg/queries/checkpoints.sql`：UPSERT / SELECT
- 新增 `internal/store/pg/queries/run_events.sql`：批量 INSERT 终态审计
- 新增 `cmd/worker/main.go`：拼装所有组件 + graceful shutdown
- 错误处理：模型 5xx 退避重试 3 次 + fallback_model_name 切换 + tool 错误不 fail run
- 暴露 `/health` + `/metrics`（独立监听 8090 端口）

## Impact

- 影响 spec：`worker-eino` ADDED Requirements（pool 实现、Runner 加载顺序、CheckpointStore SQL、心跳协程、事件转换映射、run_events 落库、模型错误重试策略）
- 影响代码：
  - 新建 `internal/worker/{pool,runner,heartbeat,cancel}.go`
  - 新建 `internal/worker/checkpoint/pg_store.go`
  - 新建 `internal/store/pg/queries/runs_worker.sql` / `checkpoints.sql` / `run_events.sql`
  - 新建 `cmd/worker/main.go`
  - 修改 `internal/config/schema.go`：增 `worker` 段

## Dependencies

- `add-schema-runs-and-runtime`（runs / run_events / threads_meta / thread_data 表）
- `add-schema-agents`（agents / team_models 表）
- `add-model-management`（LLMProvider + LoadModel）
- `add-plugin-registry`（LoadCapabilities）
- `add-streambridge-redis`（Publisher / SubscribeCancel）
- `bootstrap-postgres-and-redis`（PG / Redis 连接）
- `bootstrap-config-and-logging`（config / slog）

## Non-goals

- 不实现 cancel HTTP 端点（`add-run-cancel-mechanism` 负责入口）
- 不实现 async MCP 回调注入（`add-async-mcp-callback`）
- 不实现 memory middleware（`add-memory-system`）
- 不实现 quota middleware（`add-rate-limit-quota`）
- 不实现 cronjob 超时巡检（`add-cronjobs-and-cleanup`，本 proposal 仅记录约定 SQL）
- 不实现 K8s Helm chart（`add-monitoring-and-helm`）
- 不实现 thread_data / threads_meta CRUD（仅 Worker 写关键字段）
