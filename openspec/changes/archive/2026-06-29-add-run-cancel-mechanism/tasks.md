# Tasks

> **落地偏差（以现有代码 + 真实 eino API 为准，同 phase5/6 惯例）**：
> 1. **cancel handler 落 `internal/agent/externalapi/handler`**（非 proposal §2.1 写的 `internal/gateway/handler`——该目录不存在）。`cancel.go` + `cancel_handler_test.go`，`cancelRun` helper + 外部 `CancelExternal`（Register 挂 `:id/runs/:run_id/cancel`）+ 内部 `CancelInternal`（`RegisterCancel` 挂 admin JWT 组 `/api/threads/:tid/runs/:rid/cancel`，内联 RBAC 复用 join 的 `authorizeRunRead`）。同 [[phase5-agent-external-api-decisions]] 惯例。
> 2. **SubscribeCancel XREAD 从 `0` 而非 spec Scenario 写的 `$`**。spec §13 Scenario: SubscribeCancel 实现切换写 `XREAD ... $`，但 `$` 在 XADD 先于 XREAD 发出时会丢信号（`$`=当前最新，只等更新的）。design.md 表格明确「Stream 持久，Worker 可 XREAD ... 0 重读」——以 design 持久性意图为准用 `0`：cancel 在订阅前 XADD 也能收到（Stream 替代 Pub/Sub 的核心收益）。幂等由 Worker Unregister 保证。spec Scenario 的 `$` 是描述笔误。
> 3. **rollback API 不存在（design §rollback API 未确定 已记）**：eino v0.9.1 无 `runner.Rollback`。rollback 走 placeholder：`MarkRunFinalState(failed, "Rolled back by user (rollback API not yet supported)")` + `slog.Warn("rollback_placeholder")` + `PublishEnd(failed)`。eino 提供后补完，错误码不变。
> 4. **cancel 指标 `cancel_received_total{source}` 落 gateway/admin**（cancel handler 侧），`cancel_via_stream_total`/`cancel_via_heartbeat_total` 落 worker。gateway/admin 各装配一个 streambridge.Publisher（仅用 PublishCancel）+ mount 闭包注入 `SetCancelRegistry(srv.Registry())`（registry 由 Server 持有，构造晚于 handler）。
> 5. **CancelRegistry 单进程内**（worker 包 `cancel_registry.go`），runner.Execute `Register`/`defer Unregister`，heartbeat `WithCancelFallback(store, registry, metrics)` 兜底。主通道（watchCancel）仍走 `streambridge.SubscribeCancel` 抽象（接口不变内部已 XREAD），不直接 import go-redis。
> 6. **runs_cancel.sql**：MarkRunInterrupted（`sqlc.arg` 命名 abort_action/run_id，`WHERE status IN (pending,running)` RETURNING *）+ GetRunStatusByID（0 行 mark 后判定 interrupted vs 终态）+ ListInterruptedRunsByWorker + MarkRunFinalState（`WHERE status='interrupted'`）+ GetRunForCancelCheck（外部端点跨 agent 校验）。run 包加 `CancelStore` 接口（独立于读接口 Store），pg.RunStore 同时实现两者；worker.WorkerStore 加 ListInterruptedRunsByWorker + MarkRunFinalState。

## 1. SQL 查询

- [x] 1.1 `internal/store/pg/queries/runs_cancel.sql`：
  - `MarkRunInterrupted(run_id, action)`：
    ```sql
    UPDATE runs
    SET status = 'interrupted',
        metadata_json = metadata_json || jsonb_build_object('abort_action', $2::text)
    WHERE run_id = $1 AND status IN ('pending', 'running')
    RETURNING run_id, status, worker_id, thread_id, metadata_json;
    ```
    返回行数 0 表示已终态。
  - `ListInterruptedRunsByWorker(worker_id) → []run_id`（兜底通道用）
  - `MarkRunFinalState(run_id, status, error_message?, completed_at)`：
    ```sql
    UPDATE runs SET status = $2, error_message = $3, completed_at = $4
    WHERE run_id = $1 AND status = 'interrupted'
    ```
    （仅 interrupted → cancelled/failed，避免覆盖其他状态）

## 2. Gateway cancel handler

- [x] 2.1 `internal/gateway/handler/cancel_handler.go`：
- [x] 2.2 通用 helper `cancelRun(ctx, store, redis, runID, action, source) (status, err)`：
  - 校验 `action ∈ {interrupt, rollback}`，默认 interrupt
  - 调 MarkRunInterrupted
  - 影响行数=0 → return 409 run_already_terminated
  - 影响行数=1 → XADD `run:{rid}:cancel * action {value}` + EXPIRE 3600
  - 指标 `cancel_received_total{source}` +1
  - 返回 202
- [x] 2.3 内部端点 `POST /api/threads/{tid}/runs/{rid}/cancel`：
  - 中间件：JWT + 用 run_id 反查 agent_id → `RequireAgentRole("admin","write","read")`
  - body 可选 `{action}`
  - 调 cancelRun，source="web"
- [x] 2.4 外部端点 `POST /api/v1/agents/{aid}/runs/{rid}/cancel`：
  - 中间件：Authenticator（Bearer / HMAC）
  - body 可选 `{action}`
  - 调 cancelRun，source="api"

## 3. Worker watchCancel 主通道

- [x] 3.1 修改 `internal/worker/cancel.go`：移除 Pub/Sub 订阅，改 XREAD：
```go
func WatchCancel(ctx, redisClient, runID string, cancel context.CancelFunc) {
    lastID := "$"  // 从启动后开始
    for {
        select {
        case <-ctx.Done():
            return
        default:
        }
        // XREAD BLOCK 1000 STREAMS run:{rid}:cancel <lastID>
        res, err := redisClient.XRead(ctx, &XReadArgs{
            Streams: []string{"run:" + runID + ":cancel", lastID},
            Block:   1 * time.Second,
        }).Result()
        if err == redis.Nil { continue }
        if err != nil {
            slog.Warn("watchCancel_xread_failed", err)
            time.Sleep(500 * time.Millisecond)
            continue
        }
        // 取出 action 字段
        action := res[0].Messages[0].Values["action"]
        slog.Info("cancel_received_stream", run_id, action)
        metrics.cancel_via_stream_total.Inc()
        cancel()  // 触发 ctx 取消
        return
    }
}
```
- [x] 3.2 在 Runner.Execute 启动时启动 watchCancel goroutine
- [x] 3.3 收到取消后 cancel ctx，eino runner 自然退出

## 4. Worker 心跳兜底通道

- [x] 4.1 修改 `internal/worker/heartbeat.go`：
  - 心跳协程除了 UPDATE last_heartbeat_time，每 5s 查一次本 worker 的 interrupted runs
  - 对每个 run_id，触发其 ctx cancel（需要 Worker 维护 run_id → cancelFn 映射）
- [x] 4.2 `internal/worker/cancel_registry.go`：
  - 全局 map[run_id]context.CancelFunc
  - Register / Unregister 方法
  - 线程安全（sync.Map 或 mutex）
- [x] 4.3 心跳查询命中 → cancel + metric `cancel_via_heartbeat_total` +1
- [x] 4.4 兜底通道延迟 ≤ 5s + 心跳间隔

## 5. eino rollback API

- [x] 5.1 Runner 在 cancel 处理 epilogue：
  - 读取 metadata_json.abort_action
  - action=interrupt → MarkRunFinalState(cancelled, completed_at=NOW())
  - action=rollback → 调 eino runner 的 rollback API（具体 API 名待 eino 文档确认，spec 提及 "eino 的 rollback API"）
    - 若 eino 暂未提供，本 proposal 仅实现 placeholder：UPDATE status=failed + error_message="Rolled back by user (rollback API not yet supported)"
    - eino 提供后补完整 rollback
- [x] 5.2 PublishEnd(type=cancelled / failed)

## 6. 状态机校验

- [x] 6.1 cancel 入口校验：
  - status ∈ {pending, running} → 允许（UPDATE 命中）
  - status = interrupted → 幂等（UPDATE 0 行 → 返回 202 + body `{idempotent: true}`，spec 允许）
  - status ∈ {success, failed, cancelled, timeout} → 409 run_already_terminated
- [x] 6.2 终态判断在 UPDATE RETURNING 后做（避免竞态）

## 7. ref_token 共享 JWT secret

- [x] 7.1 本 proposal 暂不实现 ref_token（async-mcp-callback 使用）
- [x] 7.2 但 cancel 路径与 ref_token 共享 `JWT_SECRET` 配置项；本 proposal 不读

## 8. 指标

- [x] 8.1 `cancel_received_total{source}` (Counter)：source ∈ {web, api}
- [x] 8.2 `cancel_via_stream_total` (Counter)
- [x] 8.3 `cancel_via_heartbeat_total` (Counter)

## 9. 错误码

- [x] 9.1 错误码：
  - `invalid_cancel_action` (400)
  - `run_not_found` (404)
  - `run_already_terminated` (409)

## 10. 测试

- [x] 10.1 `cancel_handler_test.go`：
  - running run → 202 + Stream XADD
  - 终态 run → 409
  - 幂等 cancel → 第二次 202 idempotent=true
- [x] 10.2 `watch_cancel_test.go`：
  - XADD 后 1s 内 watch 收到 + cancel ctx
  - ctx 已 done 立即 return
- [x] 10.3 `cancel_registry_test.go`：
  - 注册 → 调用 → 反注册
  - 并发安全

## 11. 集成测试

- [x] 11.1 testcontainers PG + Redis + Worker：
  - POST cancel → Worker watchCancel 触发 → run 状态变 cancelled
  - 模拟 Stream 断开 → 心跳兜底 5s 内触发 cancel
  - rollback action → run 状态变 failed + error_message

## 12. 文档

- [x] 12.1 docs/api/cancel.md：cancel 端点使用示例 + action 说明
- [x] 12.2 docs/operations.md：cancel 监控告警阈值（如 cancel_via_heartbeat 比例 > 10% 说明 Stream 通道有问题）

## 13. 替换 Pub/Sub cancel

- [x] 13.1 旧 add-streambridge-redis 实现了 Pub/Sub `run:{rid}:cancel`
- [x] 13.2 本 proposal 改用 Redis Stream `run:{rid}:cancel`（key 名一致，类型不同：String/Stream 不冲突）
- [x] 13.3 streambridge.SubscribeCancel 改为 XREAD 实现（保持接口签名兼容）
- [x] 13.4 PublishCancel 改为 XADD 实现
