# Change: Run 取消机制（双通道）

## Why

`async-callback` spec 定义了 Run 取消的完整流程：用户从 Gateway 发起 cancel → UPDATE runs.status='interrupted' + Redis Stream XADD → Worker 主通道（XREAD）+ 兜底通道（5s 心跳查 DB）双重监听 → 取消 eino runner 后置终态。

本 proposal 实现：

1. Gateway 内部与外部 cancel 端点
2. 取消状态机（interrupted → cancelled / failed）
3. Worker 端 watchCancel goroutine（主通道 XREAD）+ 心跳查询兜底通道
4. rollback 模式调用 eino rollback API
5. cancel 监控指标

`add-worker-with-eino` 已实现 `Subscriber.SubscribeCancel`（Pub/Sub 监听），本 proposal 改造为 **XREAD + 心跳兜底** 的双通道版本（更可靠），并 deprecation Pub/Sub 通道的占位实现。

> **注意**：spec `async-callback` 与 `redis-streambridge` 在 cancel 通道选择上略有重叠。本 proposal 选 `Stream + 心跳兜底` 作为最终方案，`redis-streambridge` 中 Pub/Sub cancel 频道作为过渡兼容保留，逐步迁移。

## What Changes

- 新增 cancel 端点：
  - 内部 `POST /api/threads/{tid}/runs/{rid}/cancel`（JWT + RBAC）
  - 外部 `POST /api/v1/agents/{aid}/runs/{rid}/cancel`（Bearer / HMAC）
- 实现 `body.action ∈ {interrupt, rollback}`，默认 `interrupt`
- UPDATE runs.status='interrupted' + metadata_json 写 abort_action
- XADD `run:{rid}:cancel * action {value}`（用 Stream 不是 Pub/Sub）
- Worker watchCancel goroutine：`XREAD BLOCK 1000 STREAMS run:{rid}:cancel $`
- Worker 心跳协程兼任兜底：每 5s 查 `SELECT run_id FROM runs WHERE worker_id=? AND status='interrupted'`
- rollback 模式调用 eino runner rollback API → status=failed `error_message="Rolled back by user"`
- 取消状态机：
  - interrupted → cancelled (interrupt 完成)
  - interrupted → failed (rollback 完成)
  - 终态 cancel → 409
- 新增 Prometheus 指标：
  - `cancel_received_total{source}`
  - `cancel_via_stream_total`
  - `cancel_via_heartbeat_total`
- 修改 `add-worker-with-eino` 的 cancel.go：从 Pub/Sub 切到 Stream + 心跳兜底

## Impact

- 影响 spec：`async-callback` ADDED Requirements（cancel 端点装配、状态机实现、Worker 双通道、rollback 模式细节、指标）
- 影响代码：
  - 新建 `internal/gateway/handler/cancel_handler.go`
  - 新建 `internal/store/pg/queries/runs_cancel.sql`
  - 修改 `internal/worker/cancel.go`：替换为 watchCancel + 心跳兜底
  - 修改 `internal/worker/heartbeat.go`：增加 status='interrupted' 检查
  - 修改 `internal/gateway/server.go` 注册路由

## Dependencies

- `add-schema-runs-and-runtime`（runs 表）
- `add-rbac-middleware`（RequireAgentRole）
- `add-agent-credentials`（外部 Authenticator）
- `add-worker-with-eino`（Worker 已有 cancel goroutine 占位）
- `add-streambridge-redis`（Stream 基础设施）
- `bootstrap-postgres-and-redis`（PG / Redis）

## Non-goals

- 不实现 async MCP callback（`add-async-mcp-callback`）
- 不实现 cancel 后的 cleanup（如清理 thread_data，由 cronjob）
- 不实现"取消整个 thread"批量操作（v0.2）
- 不实现 cancel 前的"确认弹窗"业务逻辑（前端 proposal）
- 不实现 Stream cancel 通道的全局 TTL 管理（依赖 streambridge spec 的 1h TTL）
