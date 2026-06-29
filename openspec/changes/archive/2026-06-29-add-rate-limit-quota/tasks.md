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

## 18. 落地偏差（apply 时以现有代码/schema 为准）

1. **ctx key 名对齐现有代码**：tasks 1.2 写 `api_token_id`/`user_id`/`caller_agent_id`，实际现有常量是 `credentials.CtxAPITokenID="auth_api_token_id"` / `httpserver.CtxUserID="user_id"` / `a2ahandler.CtxA2ACallerAgentID="a2a_caller_agent_id"`。ResolveCaller 按真实常量读。
2. **Authenticator 加写 CtxAPITokenID**：design §103 要求 per-token 隔离（caller=`token:<id>`），但 phase5 Authenticator 只把 agent_id 写进 ctx（token_id 仅用于 last_used_at flush）。本 change 在 AuthMiddleware 加 `c.Set(CtxAPITokenID, auth.tokenID)`（Bearer 有值/HMAC 空串），让 QuotaMiddleware 拿到 token_id。侵入面：phase5 加一个 ctx key + 常量。
3. **handler 落 `internal/ratelimit/handler`**（非 proposal 写的 `internal/gateway/handler`——该目录不存在，同 phase4/5/6/8 internal/{domain}/handler 惯例）。Reconciler 落 `internal/ratelimit`（Worker 侧调用，不落 internal/worker 避 worker↔ratelimit 循环 import）。
4. **agent_quotas 4 维度都是列非 JSONB**（0004 schema 确认：total_tokens_limit BIGINT / total_tokens_window day|week|month / per_user_daily_limit INTEGER / per_user_hourly_limit INTEGER / rpm_limit INTEGER / soft_limit BOOLEAN / enabled BOOLEAN / updated_by VARCHAR）。QuotaConfig 用 int64 统一所有 limit（INTEGER 列 int32↔int64 转换在 pg store）。
5. **QuotaStore + HistoryStore 接口在 ratelimit 包定义**（消费侧，避 worker↔ratelimit 循环；pg.QuotaStore 实现，同 run.CancelStore 模式）。
6. **RedisCounter 用 RedisCmds 接口**（导出接口，单测 fake，集成 testcontainers 真 Redis；key 构造 + TTL/EXPIREAT 窗口边界逻辑是核心，单测覆盖）。
7. **ResolveCaller 接 *gin.Context 非 c.Request.Context()**：gin.Set 值存 gin.Context 内部 map，不出现在 c.Request.Context()（stdlib ctx）。middleware 传 `c`（gin.Context 实现 context.Context，且 ctxKey 走 ginCtx.Get 分支）。
8. **无新 migration**（schema 全在 0004 agent_quotas + 0005 runs.metadata_json）。
9. **token_preallocated 经 CreateRunInput.WithQuota 注入 runs.metadata**：run.CreateRunInput 加 4 字段（TokenPreallocated/QuotaWindow/QuotaCaller/QuotaWarnDimensions）+ WithQuota 链式方法 + metadataJSON 加 4 JSON 字段。externalapi handler RunStream/RunWait 调 quotaFields(c) 从 gin ctx 读 QuotaMiddleware 设的值。sandbox/join 不经过 QuotaMiddleware，留空（Creator 的 omitempty 不写）。
10. **软限 run_event payload 只放 dimensions**：spec §9.2 说 payload 含 `{dimensions, limit, observed}`，但 QuotaMiddleware 只把 dimensions 写进 metadata（limit/observed 未存）。Worker appendQuotaWarnEvent 只放 dimensions + reason。
11. **gocyclo 拆 quotaCheck**：QuotaMiddleware 主函数调 checkRPM/checkUserDaily/checkUserHourly/checkTokens 4 helper（各返回 handled bool），降复杂度 <15。
12. **gosec G101**：CtxAPITokenID/CtxTokenPreallocated 字符串常量被误判为凭证，加 `//nolint:gosec` 注释（ctx key 名非凭证）。
13. **callback IP 限流落 `internal/ratelimit/CallbackIPMiddleware`**（独立中间件，key=`callback:rpm:{ip}:{yyyymmddhhmm}`，INCR+EXPIRE 65s，>limit→429；fail-open）。RegisterCallback 加 ipMW 参数。
14. **PromMetrics.NewPromMetrics 拆 Register**：gateway 在 mount 闭包外构造（quotaMW 闭包捕获），mount 内 `quotaMetrics.Register(srv.Registry())`（registry 随 srv 构造，同 eval/a2a SetMetrics 模式）。
15. **Register/RegisterCallback 签名加 middleware 参数**：externalapi handler.Register(g, auth, quotaMW) + RegisterCallback(g, ipMW)，nil=passthrough（测试/未启用）。
