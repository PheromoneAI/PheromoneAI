# Design Decisions

## Pub/Sub vs Stream cancel 通道

`redis-streambridge` spec 早期描述用 Pub/Sub 频道传 cancel 信号；`async-callback` spec 后期写「Redis Stream XADD」。两套描述并存。

| 方案 | 取舍 |
|------|------|
| Pub/Sub | 实时（< 10ms），但不持久；Worker 错过订阅就丢 |
| Stream | XADD 持久（1h TTL），Worker 可 `XREAD ... 0` 重读 |
| Stream + 心跳兜底 | 最稳，但延迟最大 5s（兜底） |

**采纳**：Stream + 心跳兜底。理由：

- 用户期望 cancel 必须生效（无论 Worker 重启还是 Stream 漏）
- Pub/Sub Worker 没订阅时丢消息 → 必须有兜底
- 心跳协程已存在（Worker 已写），共享检查 status='interrupted' 几乎零开销
- 主通道延迟 ~100ms（XREAD BLOCK 1s 微批量），用户体验已足够

实现迁移：`SubscribeCancel` 接口签名保持，内部从 SUBSCRIBE 改为 XREAD。

## 状态机两步

cancel 不直接 → cancelled / failed，而是两步：

```
pending/running → interrupted (Gateway 写入)
              → cancelled (Worker 完成 interrupt 处理)
              → failed (Worker 完成 rollback 处理)
```

`interrupted` 是「用户已请求取消，Worker 处理中」的中间态。区分原因：

- 让监控 / 调试可见 "cancel 已下达但 Worker 未响应"
- 心跳兜底通道扫描 `status='interrupted'` 触发本地 cancel
- 即使 Worker 崩溃，状态仍是 interrupted（不会被错误升级为 success）

最终态由 Worker 写：

- interrupt 完成 → cancelled
- rollback 完成 → failed
- Worker 崩溃后 cronjob 把 interrupted run 视为已"逻辑取消"，不重新调度

## rollback API 未确定

eino 文档目前未公开 `runner.Rollback(ctx, threadID)` 类 API。spec 说"调用 eino 的 rollback API"是占位描述。

**v0.1 实现策略**：

```go
if action == "rollback" {
    if rollbackFn := getRollbackFn(); rollbackFn != nil {
        rollbackFn(ctx, threadID)
        MarkRunFinalState(rid, "failed", "Rolled back by user")
    } else {
        // 占位：仅置 failed，不实际回滚 checkpoint
        MarkRunFinalState(rid, "failed", "Rolled back by user (rollback API not yet supported)")
        slog.Warn("rollback_placeholder", run_id, "eino rollback API unavailable")
    }
}
```

eino 提供后补完。本 proposal 不阻塞。

## cancel registry vs 直接 ctx

Worker 单进程内多 run 并发执行，每个 run 有独立 ctx + cancel fn。兜底通道（心跳协程）需要按 run_id 找到对应 cancel fn → 用全局 registry：

```go
type CancelRegistry struct {
    mu sync.RWMutex
    m  map[string]context.CancelFunc
}

func (r *CancelRegistry) Register(runID string, cancel context.CancelFunc)
func (r *CancelRegistry) Cancel(runID string) bool
func (r *CancelRegistry) Unregister(runID string)
```

Runner.Execute：

- 启动时 Register
- 完成时 Unregister

主通道（watchCancel goroutine）直接持有 cancel fn，不查 registry；兜底通道通过 registry 查。

## 幂等 cancel 返回

| 二次取消同一 run | 行为 |
|------------------|------|
| 已 interrupted | UPDATE 0 行 → 但已经发过 XADD，再发一次无害（worker 收到忽略）→ 返回 202 `{idempotent: true}` |
| 已 cancelled / failed | UPDATE 0 行（status 不匹配）→ 409 run_already_terminated |

两者区别：interrupted 仍可重发 cancel（Worker 还在处理），终态拒绝。

实现：MarkRunInterrupted SQL `WHERE status IN ('pending','running')`：

- 命中 → 写 interrupted + 发 XADD + 202
- 未命中且 SELECT status=interrupted → 仅 202 idempotent
- 未命中且 SELECT status 终态 → 409

## XADD 而非 XADD MAXLEN

`run:{rid}:cancel` Stream 只需 1-2 条消息（一次 cancel 就 1 条，幂等可能 2-3 条），不设 MAXLEN：

```
XADD run:{rid}:cancel * action interrupt
EXPIRE run:{rid}:cancel 3600
```

每次 XADD 后 EXPIRE 续 1h。Worker 完成处理（Unregister）时不主动 XDEL（Stream TTL 自动清）。

## ctx 嵌套

Runner.Execute 内：

```go
runCtx, runCancel := context.WithCancel(ctx)
defer runCancel()
registry.Register(runID, runCancel)
defer registry.Unregister(runID)

go watchCancel(runCtx, redisClient, runID, runCancel)

// eino 执行 runCtx
runner.Run(runCtx, ...)
```

任一 cancel 触发：

- 主 ctx cancel → runCtx cancel → eino 退出
- watchCancel cancel → runCtx cancel → eino 退出
- 心跳兜底 → registry.Cancel(runID) → runCancel → eino 退出

## 监控分流告警

| 指标 | 健康阈值 |
|------|----------|
| cancel_via_stream_total / cancel_received_total | > 95% 正常 |
| cancel_via_heartbeat_total / cancel_received_total | < 5% 正常 |
| 兜底比例 > 10% | P2 告警：Stream 通道有问题 |
| 兜底比例 > 30% | P1 告警：Redis 异常 |

告警规则由 `add-monitoring-and-helm` 实现，本 proposal 仅暴露指标。

## 外部 cancel 端点的 agent_id 校验

`/api/v1/agents/{aid}/runs/{rid}/cancel`：

- Authenticator 已校验 token 关联的 agent_id == URL agent_id
- 还需校验 run 的 agent_id == URL agent_id（防止用 token A 取消 token B 的 run）：
```sql
SELECT 1 FROM runs WHERE run_id=$rid AND agent_id=$aid LIMIT 1
```
不命中 → 404 run_not_found

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| context-aware cancellation 库 | Go 标准 context 已够 |
| event-driven framework | 简单 watcher 自实现 |

## 进程装配归属

按 `openspec/ARCHITECTURE.md`：

| 模块 | 装配在 | 用途 |
|------|--------|------|
| 内部 cancel 端点 `POST /api/threads/{tid}/runs/{rid}/cancel` | **admin** | JWT + RequireAgentRole 鉴权 |
| 外部 cancel 端点 `POST /api/v1/agents/{aid}/runs/{rid}/cancel` | **gateway** | Authenticator (Bearer/HMAC) |
| 共用 `cancelRun(ctx, store, redis, runID, action, source)` helper | `internal/agent/cancel/`，admin + gateway 共享 | source 参数区分 "web" / "api" 用于指标 |
| `MarkRunInterrupted` SQL + Stream XADD 逻辑 | 共享 store 层 | 两个 cmd 调用同一份 |
| Worker watchCancel goroutine（XREAD 主通道）| **worker** | Runner.Execute 启动时 spawn |
| Worker 心跳兜底（每 5s 查 status='interrupted'）| **worker** | 心跳协程兼任 |
| `internal/worker/cancel_registry.go`（map[run_id]CancelFunc）| **worker** | 单进程内并发安全 |
| rollback API 调用 | **worker** | eino runner 内执行 |
| `cancel_received_total` / `cancel_via_*` 指标 | 各进程暴露各自部分 | source label 区分 |
