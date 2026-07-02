# Design Decisions

## 信号量 vs goroutine 池库

| 方案 | 取舍 |
|------|------|
| 自实现 `chan struct{}` 信号量 | 50 行代码搞定，零依赖 |
| ants / tunny / 第三方池 | 多余依赖，性能差异极小 |

**采纳**：自实现。Worker pool 主循环模式简单清晰：

```go
for {
    select {
    case <-ctx.Done():
        return
    case p.sem <- struct{}{}:
        task, err := p.store.FetchAndLock(ctx, p.workerID)
        if err == store.ErrNoTask {
            <-p.sem
            time.Sleep(200 * time.Millisecond)
            continue
        }
        p.wg.Add(1)
        go func() {
            defer func() { <-p.sem; p.wg.Done() }()
            p.runner.Execute(ctx, task)
        }()
    }
}
```

## Advisory Lock vs FOR UPDATE SKIP LOCKED

spec 提到 "Advisory Lock + SELECT FOR UPDATE SKIP LOCKED"，实际 SQL 仅用后者 + EXISTS 子查询（同 thread 互斥）：

- `SKIP LOCKED` 让多 Worker 同时尝试时直接跳过已锁定行（不阻塞）
- 子查询 `NOT EXISTS` 实现 thread 级互斥
- 不需要显式 `pg_advisory_xact_lock(...)`（已被 row lock 覆盖）

未来若 `runs` 表行数巨大、子查询变慢，可加 partial index：

```sql
CREATE INDEX ix_runs_running_thread ON runs(thread_id) WHERE status='running';
```

## fetch idle 200ms 取舍

| 间隔 | 取舍 |
|------|------|
| 50ms | 高响应，但空轮询时 QPS 50 / Worker |
| 200ms | 平衡 |
| 1s | 低开销但用户感知延迟 |
| LISTEN/NOTIFY | 实时但增加 PG 复杂度 |

**采纳**：200ms 固定（可配）。

升级路径：未来若 pending run 频繁堆积，可 `LISTEN pending_run_inserted` + Gateway 在写 pending 时 `NOTIFY`，让 Worker 实时唤醒。本 proposal 不实现。

## CheckpointStore 接口冲突

eino 的 `adk.CheckPointStore` 接口签名：

```go
type CheckPointStore interface {
    Get(ctx context.Context, id string) ([]byte, bool, error)
    Set(ctx context.Context, id string, data []byte) error
}
```

pheromoneai 的 PG 实现完全遵循此签名。`id` 字段由 eino 决定（通常是 thread_id），pheromoneai 不解析。

`checkpoints` 表已在 `add-schema-runs-and-runtime` 提供（schema 含 `id varchar primary key, data jsonb, updated_at`）。

## 事件 seq vs entry_id

| 字段 | 用途 |
|------|------|
| `seq` | Runner 内单调递增计数器，从 0 开始 |
| `entry_id` | Redis Stream XADD 自动分配（如 "1234567890-0"） |

`seq` 用于：
- `run_events` 表主键 `(run_id, seq)`，恢复有序事件
- 客户端日志诊断

`entry_id` 用于：
- SSE `id:` 字段
- 浏览器断线重连 `Last-Event-ID`

两者无映射关系（Stream 重启 / TTL 失效后 entry_id 会重置，seq 不会）。

## 模型重试策略

```
主模型 (max 3 次)
  ├─ 500ms 退避
  ├─ 1s
  └─ 2s
  ↓ 仍失败
Fallback 模型 (1 次)
  ↓ 仍失败
run failed (error_message="model_unavailable")
```

理由：

- 退避避免雪崩
- 主模型 3 次后切 fallback 不再继续等（用户体验）
- fallback 仅 1 次（已降级，再失败说明问题严重）

不实现：

- 跨 Provider 自动选择（v0.2）
- 模型熔断器（hystrix 风格）

## Tool 错误不 fail run

eino 设计原则：Tool 错误是 LLM 可处理的信息，不应中断流程。

```go
result, err := tool.Invoke(ctx, args)
if err != nil {
    // 包装为 tool_result，is_error=true
    emit(ToolResultEvent{IsError: true, Content: err.Error()})
    // 不 return err
}
```

LLM 收到错误 tool_result 后可以：
- 改写参数重试
- 切换其他 tool
- 直接回复用户"该操作失败"

只有当 Tool 错误是结构性的（如 Skill 未找到、MCP 断连无法恢复），Runner 才 fail run（在 LoadCapabilities 阶段就已捕获）。

## run_events 落库时机

| 时机 | 取舍 |
|------|------|
| 实时（每 Publish 一次写 PG） | 高写入压力，影响 Worker 吞吐 |
| 终态批量 | 简单，Stream 1h TTL 兜底事件可见性 |

**采纳**：终态批量。Worker 完成 run 后：

```go
// 从 Stream 读所有事件
events := readAllStreamEntries(runID)
// 批量 INSERT
store.BatchInsertRunEvents(runID, events)
// 清理 Stream
redis.XDEL(streamKey, ...)
```

Stream TTL 1 小时 vs run_events 永久保留：

- 短期（1h 内）查实时事件：从 Stream 拉
- 长期审计：从 run_events 拉

## 沙盒识别从 metadata 读

`runs.metadata_json.sandbox` 字段由 Gateway 写入（沙盒端点统一标记）。Worker 读到后：

- 跳过 Agent.status == published 校验
- 跳过配额（add-rate-limit-quota 处理）
- run_events 仍正常落库（沙盒也有审计需求）

不通过 thread_id 前缀判断的原因：metadata 显式标记更稳健（前缀可能被未来命名规则变更）。

## /metrics 端口隔离

Worker `/health` + `/metrics` 在独立 HTTP server 监听 8090：

- 与 Gateway 端口（8080）不冲突
- K8s liveness probe / Prometheus scrape 简单
- Worker 不接外部业务请求，独立小 server 即可

## 模型 / 能力缓存策略

Worker 内：
- `LoadModel` 内置 LRU（add-model-management 实现）
- `LoadCapabilities` 内置 LRU（add-plugin-registry 实现）

Runner 每次 Execute 都调一次 Load*，命中缓存即可。失效由 Redis Pub/Sub 触发。

不在 Runner 内再加一层缓存（已足够）。

## 心跳粒度

| 间隔 | 取舍 |
|------|------|
| 1s | 太频繁，PG 压力大 |
| 5s | 平衡 |
| 10s | 心跳超时阈值（30s）容忍度低 |

**采纳**：5s ticker，一条 SQL 批量更新该 Worker 所有 running run。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| ants / tunny goroutine 池 | 自实现足够 |
| sony/gobreaker（熔断器） | 模型重试有限次数，v0.2 评估熔断器 |
| go-resilience / failsafe | 同上 |
| zap / zerolog | 已选 slog |
| nakabonne/ali (pool 监控) | promhttp 已够 |
