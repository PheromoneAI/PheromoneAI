# Tasks

## 1. caller 解析

- [ ] 1.1 `internal/ratelimit/caller_resolver.go`：
```go
func ResolveCaller(ctx context.Context) (string, error)
```
- [ ] 1.2 优先级：
  1. ctx 含 `api_token_id` (来自 Bearer/HMAC 中间件) → `"token:"+id`
  2. ctx 含 `user_id` (JWT) → `"user:"+id`
  3. ctx 含 `uid` (IM 渠道，v0.2 占位) → `"uid:"+uid`
  4. ctx 含 `caller_agent_id` (A2A) → `"agent:"+id`
  5. 都没有 → `error caller_unknown`

## 2. Redis 计数器

- [ ] 2.1 `internal/ratelimit/redis_counter.go`：
- [ ] 2.2 Key 模板：
  - `quota:{agent_id}:tokens:{window}` （window=day/week/month）
  - `quota:{agent_id}:user:{caller}:d:{yyyymmdd}`
  - `quota:{agent_id}:user:{caller}:h:{yyyymmddhh}`
  - `quota:{agent_id}:rpm:{yyyymmddhhmm}`
- [ ] 2.3 操作封装：
  - `IncrRPM(ctx, agentID) (count, err)`：INCR + EXPIRE 65s
  - `IncrUserDaily(ctx, agentID, caller) (count, err)`：INCR + EXPIRE 25h
  - `IncrUserHourly(ctx, agentID, caller) (count, err)`：INCR + EXPIRE 65min
  - `IncrTokens(ctx, agentID, window, delta) (count, err)`：INCRBY + EXPIREAT 窗口边界
  - `DecrTokens(ctx, agentID, window, delta) error`：DECRBY（回滚 / 核账负数）
- [ ] 2.4 EXPIREAT 窗口边界：
  - day → 次日 00:00:00 UTC
  - week → 下周一 00:00:00
  - month → 次月 1 日 00:00:00

## 3. QuotaMiddleware

- [ ] 3.1 `internal/ratelimit/middleware.go`：
```go
func QuotaMiddleware(qs QuotaStore, rc *RedisCounter) gin.HandlerFunc
```
- [ ] 3.2 流程：
  1. 从 URL 路径取 agent_id
  2. SELECT agent_quotas（命中缓存 LRU 30s）
  3. 无行或 enabled=FALSE → c.Next() 放行
  4. 检测 metadata（沙盒 / 评估）→ 放行（由 handler 在 c.Set 前提供 hint，或重设计）
     - 简化：本 proposal 中间件无 metadata 上下文，沙盒/评估专门走非外部路由
  5. ResolveCaller → 无法识别 403 caller_unknown
  6. RPM 检查（IncrRPM > rpm_limit → 429 rpm_exceeded）
  7. 每用户每日 / 每小时 检查（INCR > limit → 429 user_quota_exceeded）
  8. Token 预占（按字符数 * 0.5 估算 input tokens，或固定 1000）→ IncrTokens 超限 → DecrTokens 回滚 + 429 tokens_exceeded
  9. 全通过：c.Set("token_preallocated", estimated) + 响应头 X-RateLimit-*
- [ ] 3.3 soft_limit=true 时仅指标自增 + 写入 `c.Set("quota_warn_dimensions", [...])`，不返回 429

## 4. 响应头

- [ ] 4.1 通过中间件后写响应头：
  - `X-RateLimit-Limit-RPM`, `X-RateLimit-Remaining-RPM`
  - `X-RateLimit-Limit-Daily`, `X-RateLimit-Remaining-Daily`
  - `X-RateLimit-Limit-Tokens`, `X-RateLimit-Remaining-Tokens`
- [ ] 4.2 触达限流时：
  - `Retry-After: {seconds_to_window_reset}`
  - body 详细错误码

## 5. 替换占位

- [ ] 5.1 `add-agent-external-api` 中 `v1.Use(rateLimit.Middleware())` 替换为本 proposal 实现
- [ ] 5.2 `add-async-mcp-callback` 的 callback 路由组限流：用 IP 维度（v0.1 简化：固定 60 req/min/IP，不依赖 agent_quotas）

## 6. token_preallocated 注入 runs

- [ ] 6.1 Gateway 在 CreateRun 入口（add-agent-external-api 的 helper）写 metadata_json：
  - `metadata_json.token_preallocated = estimated`
  - `metadata_json.caller_id = "token:xxx"` 或类似
- [ ] 6.2 Worker reconciler 从此字段读

## 7. Worker Token 核账

- [ ] 7.1 `internal/ratelimit/token_reconciler.go`：
```go
func Reconcile(ctx, rc, run *Run) error
```
- [ ] 7.2 触发：Runner.Execute 完成（终态）后调用
- [ ] 7.3 流程：
  - sandbox/eval → 跳过
  - run.status=success → delta = run.TotalTokens - preallocated → IncrTokens(delta)（delta 可为负数）
  - run.status ∈ {failed, cancelled, timeout} → DecrTokens(preallocated) （全回滚）
- [ ] 7.4 失败：WARN 日志 + metric `agent_quota_redis_errors_total{operation="reconcile"}` +1，不影响主流程

## 8. quota CRUD handler

- [ ] 8.1 `GET /api/agents/{name}/quota`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 返回 agent_quotas 行或 default
- [ ] 8.2 `PUT /api/agents/{name}/quota`：
  - 中间件：`RequireAgentRole("admin")`
  - UPSERT
  - 写审计日志
- [ ] 8.3 `DELETE /api/agents/{name}/quota`：
  - 中间件：`RequireAgentRole("admin")`
  - DELETE 该 agent_id 的行
- [ ] 8.4 `GET /api/agents/{name}/quota/usage`：
  - 中间件：`RequireAgentRole("admin","write","read")`
  - 从 Redis 读当前用量
  - 通过 SCAN 拿 top callers（最多 20 条）
- [ ] 8.5 `GET /api/agents/{name}/quota/history?days=7`：
  - 从 runs 表聚合 Token / 请求数
  - 按天分桶

## 9. 软限事件记录

- [ ] 9.1 soft_limit=true 时 c.Set("quota_warn_dimensions", []string{"rpm", "user_hourly"})
- [ ] 9.2 Worker 完成 run 时读取 metadata，若曾触发软限 → INSERT run_events `event_type=quota_warn`
- [ ] 9.3 写入 metadata.quota_warn_dimensions（在 Gateway 写入 runs 时存）

## 10. 错误码

- [ ] 10.1 错误码：
  - `quota_exceeded` (429) — 通用
  - `rpm_exceeded` (429)
  - `user_quota_exceeded` (429)
  - `tokens_exceeded` (429)
  - `caller_unknown` (403)

## 11. 指标

- [ ] 11.1 `agent_quota_breach_total{agent_id, dimension}` (Counter)
- [ ] 11.2 `agent_quota_tokens_used{agent_id, window}` (Gauge)
- [ ] 11.3 `agent_quota_rpm_current{agent_id}` (Gauge)
- [ ] 11.4 `agent_quota_check_duration_seconds` (Histogram)
- [ ] 11.5 `agent_quota_redis_errors_total{operation}` (Counter)

## 12. Redis 不可用降级

- [ ] 12.1 任何 Redis 操作错误 → metric `agent_quota_redis_errors_total{operation}` +1 + ERROR 日志 + 放行
- [ ] 12.2 token_preallocated 不写 metadata（标记为 0，Worker 不核账）

## 13. 配置

- [ ] 13.1 `ratelimit:`
```yaml
ratelimit:
  enabled: true
  default_input_token_estimate: 1000   # 预占值
  quota_cache_ttl_seconds: 30
  callback_ip_rpm_limit: 60
```

## 14. agent_quotas LRU 缓存

- [ ] 14.1 中间件每次都查 PG 会慢，加 30s LRU 缓存
- [ ] 14.2 UPDATE/DELETE quota handler 同步 Invalidate(agent_id)
- [ ] 14.3 Redis Pub/Sub `quota:{agent_id}:invalidate` 跨 Gateway 实例同步（可选，v0.1 仅 TTL 兜底）

## 15. 测试

- [ ] 15.1 `caller_resolver_test.go`：优先级
- [ ] 15.2 `redis_counter_test.go`：4 个维度 INCR / DECR / TTL
- [ ] 15.3 `middleware_test.go`：
  - 各维度超限 → 429
  - soft_limit=true → 不 429 但 metric
  - Redis 故障 → 放行 + ERROR
- [ ] 15.4 `token_reconciler_test.go`：
  - success delta 修正
  - failed 全回滚
  - eval/sandbox 跳过

## 16. 集成测试

- [ ] 16.1 testcontainers PG + Redis：完整 RPM / 每用户 / Token 路径
- [ ] 16.2 软限灰度：触发后 run_events 有 quota_warn 行

## 17. 文档

- [ ] 17.1 docs/quota-design.md：4 维度详解 + 预占核账原理 + 软限使用场景
- [ ] 17.2 docs/api/quota.md：API 示例
