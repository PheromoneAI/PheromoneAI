# Run 取消（Cancel）

用户可对进行中的 run 发起取消。cancel 走双通道送达 Worker：Redis Stream（主通道，延迟 ≤ 1s）+ Worker 心跳扫描 PG `interrupted` runs（兜底通道，延迟 ≤ 心跳间隔 5s）。无论 Worker 是否在线、Stream 是否漏信号，cancel 最终都会生效。

## 端点

| 端点 | 进程 | 鉴权 | 用途 |
|------|------|------|------|
| `POST /api/v1/agents/:id/runs/:run_id/cancel` | gateway | Bearer / HMAC（Authenticator） | 外部客户端取消 |
| `POST /api/threads/:tid/runs/:rid/cancel` | admin | JWT + run 反查 agent 角色（read+） | Web 内部取消 |

两个端点行为一致，仅鉴权域与 `source` 指标标签（`api` / `web`）不同。

### 请求

```json
{ "action": "interrupt" }
```

- `action`（可选，默认 `interrupt`）：
  - `interrupt` — 停止 run，保留 checkpoint（同 thread 后续 run 可 Resume），终态 `cancelled`。
  - `rollback` — 停止 run 并标记失败，终态 `failed`，`error_message="Rolled back by user (rollback API not yet supported)"`。eino 暂无 rollback API，当前为占位（写 failed + reason）；eino 提供后补完实际 checkpoint 回滚，错误码不变。
- body 可省略（等同 `{"action":"interrupt"}`）。

### 响应

| 状态码 | 含义 | body |
|--------|------|------|
| 202 | 取消已下达 | `{"run_id":"...","status":"interrupted","idempotent":false}` |
| 202 | 幂等重取消（run 已 `interrupted`） | `{"run_id":"...","status":"interrupted","idempotent":true}`（不重复 XADD） |
| 400 | `action` 非法 | `{"error":"invalid_cancel_action",...}` |
| 404 | run 不存在 / 不属于该 agent（外部端点跨 agent） | `{"error":"run_not_found",...}` |
| 409 | run 已终态（success/failed/cancelled/timeout） | `{"error":"run_already_terminated",...}` |

## 状态机

cancel 不直接到终态，而是两步：

```
pending / running ──cancel──▶ interrupted ──Worker 处理──▶ cancelled (interrupt)
                                                   └────▶ failed (rollback)
```

- `interrupted` 是中间态：「用户已请求取消，Worker 处理中」。区分原因：
  - 监控/调试可见「cancel 已下达但 Worker 未响应」
  - 心跳兜底通道扫描 `status='interrupted'` 触发本地 cancel
  - Worker 崩溃后状态仍是 `interrupted`（不会被错误升级为 success），cronjob 视为已逻辑取消不重调度
- 终态由 Worker 写：interrupt → `cancelled`，rollback → `failed`（`MarkRunFinalState` 仅 `interrupted → cancelled/failed`，防覆盖其他终态）。

## 双通道送达

1. **主通道（Stream）**：cancel 端点 `MarkRunInterrupted`（写 `interrupted` + metadata `abort_action`）后 `XADD run:{rid}:cancel * action interrupt`（1h TTL）。Worker 每个 run 启动 `watchCancel` goroutine `XREAD BLOCK 1000 STREAMS run:{rid}:cancel 0`，收到 entry 即 cancel 本地 ctx，eino runner 退出。
2. **兜底通道（心跳）**：Worker 心跳协程每 5s 除批量刷新 `last_heartbeat_time` 外，查 `SELECT run_id FROM runs WHERE worker_id=$1 AND status='interrupted'`，命中则经 `CancelRegistry`（run_id → CancelFunc）触发对应 run 的 ctx cancel。

双通道幂等：主通道先触发 → Worker 处理后 `Unregister`，兜底再扫到该 run 时 `Cancel` 找不到 fn，跳过（不重复 cancel）。

## 监控

见 `docs/operations.md`「Cancel 通道指标与告警」。`cancel_via_heartbeat_total / cancel_received_total > 10%` 持续 5min → P2 告警（主通道异常）。

## curl 示例

```bash
# 外部（Bearer）
curl -X POST https://api.pheromoneai.example.com/api/v1/agents/agent-xxx/runs/run-yyy/cancel \
  -H "Authorization: Bearer agt-..." \
  -H "Content-Type: application/json" \
  -d '{"action":"interrupt"}'

# 内部（Web，JWT 由浏览器自动携带）
curl -X POST https://pheromoneai.example.com/api/threads/t1/runs/run-yyy/cancel \
  -H "Authorization: Bearer <jwt>" \
  -d '{"action":"rollback"}'
```
