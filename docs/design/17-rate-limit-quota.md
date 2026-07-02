# D17. API 限流与配额

> 版本：v0.1.0-draft  
> 日期：2026-06-28  
> 实施版本：v0.1

## 17.1 目标

pheromoneai 上发布的 Agent 通过 API/渠道对外服务时，需要可控的配额管理，避免：

- 单个 Agent 被恶意/异常流量打爆
- 单个调用方（IM 用户 / API token）耗尽 Agent 的 LLM Token 预算
- 平台整体超出 LLM 供应商的 RPM 上限

需求规格书 §2 MVP 明确包含的 4 个维度：

| 维度 | 说明 | 触发位置 |
|------|------|---------|
| **总 Token** | 每个 Agent 在统计周期内最多消耗的 Token 总量 | Worker 执行结束写回 |
| **每用户每日** | 每个调用方（user_id 或 uid）每日的调用次数 | Gateway 入口 |
| **每用户每小时** | 每个调用方每小时的调用次数 | Gateway 入口 |
| **RPM**（每分钟请求数） | Agent 整体的瞬时请求频率 | Gateway 入口 |

## 17.2 设计原则

1. **配额是 Agent 级配置**：Team 管理员在 Agent 详情页 → 设置 Tab 中配置，存到 `agent_quotas` 表
2. **计数走 Redis**：所有滑动窗口/周期计数器都用 Redis（INCR + EXPIRE），避免 PG 高频写
3. **检查在 Gateway，扣减在 Gateway 入口**：拒绝在源头完成；Token 计数由 Worker 执行完毕后回填
4. **共享额度的 Token 维度需"乐观预占 + 事后核账"**：调用前预扣一个保守值，调用结束按真实值修正
5. **触达限流返回标准 HTTP 429**：响应头携带 `X-RateLimit-Remaining` / `Retry-After`

## 17.3 数据模型

### 17.3.1 `agent_quotas` 表（PG，配置）

```sql
CREATE TABLE agent_quotas (
    agent_id              VARCHAR(64) PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,

    -- Token 总量（按月计周期，0/NULL = 不限）
    total_tokens_limit    BIGINT DEFAULT NULL,
    total_tokens_window   VARCHAR(16) DEFAULT 'month',          -- 'day' / 'week' / 'month'

    -- 每用户每日（次数，0/NULL = 不限）
    per_user_daily_limit  INTEGER DEFAULT NULL,

    -- 每用户每小时（次数，0/NULL = 不限）
    per_user_hourly_limit INTEGER DEFAULT NULL,

    -- RPM（每分钟请求数，0/NULL = 不限）
    rpm_limit             INTEGER DEFAULT NULL,

    -- 行为开关
    soft_limit            BOOLEAN DEFAULT FALSE,                -- true: 仅告警不拒绝
    enabled               BOOLEAN DEFAULT TRUE,

    -- 元数据
    updated_by            VARCHAR(64),
    created_at            TIMESTAMPTZ DEFAULT NOW(),
    updated_at            TIMESTAMPTZ DEFAULT NOW()
);
```

> 配额配置缺省时（无 `agent_quotas` 行 或 `enabled=false`）→ Agent 无限流。

### 17.3.2 Redis 计数器（运行时）

**所有 key 都按 `{agent_id}` 做哈希前缀**，多 Gateway 副本共享。

| 维度 | Key 模板 | 类型 | TTL | 说明 |
|------|---------|------|-----|------|
| Token 总量 | `quota:{agent_id}:tokens:{window}` | String (INT) | 窗口到期 | INCRBY 累加；周期边界靠 EXPIREAT 对齐 |
| 每用户每日 | `quota:{agent_id}:user:{caller}:d:{yyyymmdd}` | String (INT) | 25h | INCR；自然日切换自动失效 |
| 每用户每小时 | `quota:{agent_id}:user:{caller}:h:{yyyymmddhh}` | String (INT) | 65min | INCR |
| RPM | `quota:{agent_id}:rpm:{yyyymmddhhmm}` | String (INT) | 65s | INCR |

**`{caller}` 解析**：
- API Token 调用（Bearer/AK-SK）：取 `agent_api_tokens.id`
- B 端 Web 调用：取 `user_id`
- C 端 IM 渠道调用：取 `uid`
- A2A 调用：取 `caller_agent_id`（Agent 间互调按"主调方 Agent"配额累计）

**Token 预占策略**（仅 Token 维度）：
```
Gateway 入口:
  estimated = MAX(input_tokens 估算, 1000)
  current   = INCRBY(quota:{agent}:tokens:{window}, estimated)
  if current > total_tokens_limit:
      DECRBY(...) 回滚 + 429

Worker 执行结束:
  actual    = run.total_tokens
  delta     = actual - estimated
  INCRBY(quota:{agent}:tokens:{window}, delta)
```

## 17.4 Gateway 中间件

```go
// internal/gateway/middleware/quota.go

func QuotaMiddleware(store *QuotaStore, redis *redis.Client) gin.HandlerFunc {
    return func(c *gin.Context) {
        agentID := c.Param("agent_id")
        caller  := resolveCaller(c)            // user_id / uid / token_id / caller_agent_id

        quota, _ := store.GetAgentQuota(c, agentID)
        if quota == nil || !quota.Enabled {
            c.Next(); return
        }

        // 1) RPM
        if quota.RpmLimit > 0 {
            cnt, _ := redis.Incr(c, rpmKey(agentID)).Result()
            redis.Expire(c, rpmKey(agentID), 65*time.Second)
            if cnt > int64(quota.RpmLimit) {
                rejectWith429(c, "rpm exceeded", 60)
                return
            }
        }

        // 2) 每用户每小时 / 每日
        if hit, retry := checkUserWindow(redis, quota, agentID, caller); hit {
            rejectWith429(c, "user quota exceeded", retry)
            return
        }

        // 3) Token 预占
        if quota.TotalTokensLimit > 0 {
            est := estimateInputTokens(c)        // 简单估算或固定 1000
            cnt, _ := redis.IncrBy(c, tokensKey(agentID, quota.TotalTokensWindow), est).Result()
            if cnt > quota.TotalTokensLimit {
                redis.DecrBy(c, tokensKey(agentID, quota.TotalTokensWindow), est)
                rejectWith429(c, "tokens exceeded", retryUntilWindowEnd(quota))
                return
            }
            c.Set("token_preallocated", est)     // 后置中间件用于核账
        }

        c.Next()
    }
}
```

## 17.5 Worker 回填

Worker 完成一个 run 后，除了写 `runs.total_tokens`，还要把真实 Token 数同步到 Redis 计数器：

```go
// internal/worker/runner.go (执行完成处)

if quota != nil && quota.TotalTokensLimit > 0 {
    pre   := run.Metadata["token_preallocated"].(int64)
    delta := run.TotalTokens - pre
    if delta != 0 {
        redis.IncrBy(ctx, tokensKey(run.AssistantID, quota.TotalTokensWindow), delta)
    }
}
```

> 跳过预占的来源（A2A 内部调用、评估 run）按真实 Token 直接 INCRBY；不参与配额的（如评估）走 `metadata_json.eval=true` 短路跳过。

## 17.6 触达限流的响应

HTTP 状态码：`429 Too Many Requests`

响应头：
```
X-RateLimit-Limit: 100
X-RateLimit-Remaining: 0
X-RateLimit-Reset: 1719572400         # Unix 秒，窗口重置时间
Retry-After: 45                        # 秒
```

响应体：
```json
{
  "error": "quota_exceeded",
  "dimension": "per_user_hourly",
  "limit": 100,
  "retry_after_seconds": 45,
  "message": "您对该 Agent 的小时调用上限已用尽，请稍后再试"
}
```

## 17.7 软限流（告警模式）

`agent_quotas.soft_limit = true` 时：
- Gateway 中间件不再拒绝请求，但记录 metric `agent_quota_breach_total{agent_id, dimension}`
- Worker 写 `run_events` 一条 `quota_warn` 事件
- 触达后通过监控告警通知 Agent 创建者（详见 design/14-monitoring-logging.md）

**使用场景**：
- 灰度阶段先开 soft_limit 观察分布，再切硬限流
- 平台管理员定位异常调用方时临时调整

## 17.8 API 端点

| 方法 | 路径 | 说明 | 权限 |
|------|------|------|------|
| `GET` | `/api/agents/{name}/quota` | 获取当前 Agent 配额配置 | Agent Read |
| `PUT` | `/api/agents/{name}/quota` | 更新配额配置 | Agent Admin |
| `DELETE` | `/api/agents/{name}/quota` | 移除配额（恢复无限制） | Agent Admin |
| `GET` | `/api/agents/{name}/quota/usage` | 当前各维度使用量 | Agent Read |
| `GET` | `/api/agents/{name}/quota/history?days=7` | 近 N 天用量曲线 | Agent Read |

`GET /quota/usage` 响应示例：

```json
{
  "agent_id": "agent-xxx",
  "window_start": "2026-06-01T00:00:00Z",
  "window_end": "2026-07-01T00:00:00Z",
  "metrics": {
    "total_tokens": {"used": 1245678, "limit": 5000000, "remaining": 3754322},
    "rpm_current": 12,
    "rpm_limit": 60,
    "top_callers": [
      {"caller": "uid:u_001", "daily_used": 87, "daily_limit": 100},
      {"caller": "uid:u_023", "daily_used": 42, "daily_limit": 100}
    ]
  }
}
```

## 17.9 前端

Agent 详情页 → 「设置」Tab 加入"使用配额"卡片：

```
─ 使用配额 ───────────────────────────────
☑ 启用配额管理            [☐ 软限制（仅告警）]

总 Token 上限:     [5,000,000]   按 [月 ▾] 计算
每用户每日上限:    [100] 次
每用户每小时上限:  [30] 次
RPM 上限:          [60] 次/分钟

[ 查看使用统计 → ]
```

「日志」Tab 增加"配额事件"过滤项，可看到所有触达限流的 run 记录（来自 `run_events.event_type='quota_warn'`）。

## 17.10 监控指标

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `agent_quota_breach_total` | Counter | agent_id, dimension | 限流触发次数 |
| `agent_quota_tokens_used` | Gauge | agent_id, window | 当前窗口 Token 用量 |
| `agent_quota_rpm_current` | Gauge | agent_id | 当前 RPM 实时值 |
| `agent_quota_check_duration_seconds` | Histogram | — | 中间件检查耗时 |

## 17.11 将来扩展

- **配额预算池**：Team 级 Token 池，多个 Agent 共享配额
- **价格映射**：基于模型 Provider 价格表，把 Token 换算成 RMB 配额
- **动态调配**：高峰期自动放宽，低峰期收紧
- **配额市场**：把 Public Agent 的剩余 Token 出借/出租给其他 Team
- **细粒度白名单**：某些 caller 不计入用户级限流（例如平台管理员的调试调用）
