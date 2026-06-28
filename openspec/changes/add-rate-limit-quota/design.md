# Design Decisions

## 4 维度的优先级

中间件按 RPM → 每用户每日 / 每小时 → Token 预占的顺序检查：

| 维度 | 成本 | 失败后回滚 |
|------|------|-----------|
| RPM | INCR + EXPIRE | 不回滚（一分钟自动滚动，单次超限可忽略） |
| 每用户 | INCR + EXPIRE | 不回滚（同上） |
| Token | INCRBY + 估算 | 需要回滚（DECRBY） |

Token 放最后：

- 计算复杂（估算 input tokens）
- 超限时需 DECRBY 回滚预占
- 前面维度先快速拒绝，避免无谓 Token 估算

## Token 预占算法

```go
estimated := config.DefaultInputTokenEstimate  // 默认 1000
// 或更精确：按 input.messages 字符数 * 0.5
for _, msg := range input.Messages {
    estimated += len(msg.Content) / 2
}
if estimated < 500 { estimated = 500 }
if estimated > 10000 { estimated = 10000 }
```

为什么 / 2：

- 一个 token ≈ 0.75 字英文 / 0.5 字中文
- 取中庸 0.5（中文场景偏多）

为什么 500-10000 区间：

- 太低（< 500）容易让 Worker 真实 Token 远超预占，核账负担大
- 太高（> 10000）容易过早拒绝小请求

不实现：

- 用 tokenizer（如 tiktoken）精确估算（开发复杂、性能开销）
- 历史 P99 估算（v0.2 可加）

## 核账 delta 算法

```go
// run 完成时
delta := run.TotalTokens - preallocated
counter.IncrTokens(agent_id, window, delta)  // delta 可为负数
```

| preallocated | TotalTokens | delta | 效果 |
|--------------|-------------|-------|------|
| 1000 | 800 | -200 | 退还 200 Token 配额 |
| 1000 | 1500 | +500 | 补扣 500 Token |
| 1000 | 1000 | 0 | 无变化 |

失败 / 取消：全回滚 preallocated。

## 沙盒 / 评估的 metadata 检测

中间件不查 runs 表（性能差）。两种方式：

1. **客户端区分路径**：沙盒 endpoint `/api/agents/{name}/sandbox/runs/stream` 不经过 QuotaMiddleware
2. **中间件读 body**：解析 body.metadata.eval/sandbox（耗时）

**采纳**：1。沙盒走专门路径，外部 `/api/v1/*` 才有 quota，eval API 由 Phase 8 eval 子域定义独立路由（也不经过 quota）。

## RPM key 粒度

key 含 `yyyymmddhhmm`：

- 自动按分钟滚动
- 用户在 12:00:30 发请求 → key12:00；12:01:30 发请求 → key12:01（重新计数）

实际"前 60s 内"语义 != 严格的"自然 1 分钟"，但对用户体验差异极小，简单换稳定。

## 跨 Gateway 实例的缓存失效

`agent_quotas` 表 30s LRU 缓存：

| 修改时机 | 立即失效 |
|---------|---------|
| 同 Gateway 实例 | 写完 PG 后调本地 Invalidate |
| 跨实例 | 30s TTL 自然过期；或 Pub/Sub 广播失效（v0.1 仅 TTL） |

接受 30s 的"配额改动延迟生效"窗口。

## 软限模式

soft_limit=true 用于灰度：

- 不拒绝请求
- 触发 metric + 写 run_events
- 让运维 / Agent Admin 评估"实际多少用户会被限"
- 调整 limit 后改回硬限

实现：中间件检测到 soft_limit 时不调 `c.AbortWithStatus(429)`，仅 `c.Set("quota_warn_dimensions", [...])` 让 Worker 知道写 run_events。

## API Token 维度

caller 用 `token:<id>` 而不是 `user:<user_id>`：

- 一个用户可能有多个 token（CI / 个人 / 多终端）
- 限流应该按 token 隔离（避免一个 token 滥用拖累其他 token）

但展示 top_callers 时可解析 token → user 显示更友好（v0.2）。

## A2A caller

`agent:{caller_agent_id}` 表示 Agent 间调用。Agent A 调 Agent B 时：

- 对 Agent B 的配额：caller = `agent:A`
- 对 Agent A 自身：不再扣（Agent A 收到主调请求时已扣过）

这个语义反过来说：

- 一个用户调 Agent A 用 100 token，A 内部调 B 又用 50 token
- 用户对 A 计 100 token，A 对 B 计 50 token
- B 不计用户 token（隔离）

## 响应头协议

| Header | 来源 |
|--------|------|
| `X-RateLimit-Limit-RPM` | agent_quotas.rpm_limit |
| `X-RateLimit-Remaining-RPM` | rpm_limit - cnt |
| `X-RateLimit-Reset-RPM` | 当前分钟末 Unix 秒 |
| `Retry-After` | 触达时下一窗口秒数 |

不提供 `X-RateLimit-Limit`（无前缀）的总览，因为 4 个维度独立。

## Redis 失败-放行

| 选择 | 取舍 |
|------|------|
| 失败-放行 | 用户体验好，可能超额 |
| 失败-拒绝 | 一致性强，所有人都受影响 |

**采纳**：放行。理由：

- Redis 故障是基础设施问题，用户不应受影响
- 短暂超额（minutes）可接受
- ERROR 日志 + 监控告警让运维快速发现
- alarm 后人工补救可（按 runs 表统计真实 Token 用量）

## 历史曲线 SQL

```sql
SELECT 
    date_trunc('day', created_at) AS day,
    COUNT(*) AS requests,
    SUM(total_tokens) AS tokens
FROM runs
WHERE agent_id = $1
  AND created_at >= NOW() - INTERVAL '$2 days'
  AND metadata_json->>'sandbox' IS DISTINCT FROM 'true'
  AND metadata_json->>'eval' IS DISTINCT FROM 'true'
GROUP BY day
ORDER BY day ASC
```

注意：

- 排除 sandbox / eval（用 IS DISTINCT FROM 处理 NULL）
- runs 表按 created_at 索引（add-schema-runs-and-runtime 提供）

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| go-redis/redis_rate | 仍要自实现 Token 预占，少一层依赖更稳 |
| ulule/limiter | 同上 |
| tiktoken-go | 估算精度有限，不值得引入 |
| sliding window 库 | 自然窗口已够 |
