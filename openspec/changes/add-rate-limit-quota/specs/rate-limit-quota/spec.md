# Spec Delta: rate-limit-quota

## ADDED Requirements

### Requirement: QuotaMiddleware 实现顺序

系统 SHALL 在 Gateway 的 `/api/v1/agents/{id}/runs/*` 端点前置 QuotaMiddleware，按 RPM → 每用户 → Token 顺序检查，任一维度超限即返回 429。

#### Scenario: 配额未配置放行

- **WHEN** SELECT agent_quotas 返回无行 或 enabled=FALSE
- **THEN** 中间件直接 c.Next()
- **AND** SHALL NOT 进行任何 Redis 操作

#### Scenario: RPM 优先

- **WHEN** rpm_limit > 0
- **THEN** 第一个执行 `IncrRPM(ctx, agent_id)`
- **AND** count > rpm_limit → 返回 429 `rpm_exceeded`，Retry-After=60

#### Scenario: 每用户每日

- **WHEN** per_user_daily_limit > 0
- **THEN** ResolveCaller 得 caller 字符串
- **AND** IncrUserDaily(ctx, agent_id, caller)
- **AND** count > per_user_daily_limit → 429 `user_quota_exceeded`，Retry-After=该日剩余秒数

#### Scenario: 每用户每小时

- **WHEN** per_user_hourly_limit > 0
- **THEN** IncrUserHourly + 比较
- **AND** 超限 → 429 user_quota_exceeded，Retry-After=该小时剩余秒数

#### Scenario: Token 预占

- **WHEN** total_tokens_limit > 0
- **THEN** estimated = 默认 1000 或基于 input.messages 字符数估算（范围 500-10000）
- **AND** IncrTokens(window, estimated)
- **AND** count > total_tokens_limit → DecrTokens(window, estimated) 回滚 + 429 `tokens_exceeded`
- **AND** 未超限 → c.Set("token_preallocated", estimated)

#### Scenario: 全通过响应头

- **WHEN** 所有维度通过
- **THEN** 设置响应头：
  - `X-RateLimit-Limit-RPM: {rpm_limit}`
  - `X-RateLimit-Remaining-RPM: {rpm_limit - count}`
  - 同理 Daily / Hourly / Tokens
- **AND** c.Next() 让 handler 处理

### Requirement: caller 解析优先级

系统 SHALL 在 ResolveCaller 中按优先级解析 caller 字符串：API Token → user_id (JWT) → uid (IM) → caller_agent_id (A2A)。

#### Scenario: API Token 优先

- **WHEN** ctx 含 `api_token_id` （Authenticator 写入）
- **THEN** caller = `"token:" + id`

#### Scenario: JWT 用户

- **WHEN** ctx 含 `user_id` 且无 api_token_id
- **THEN** caller = `"user:" + user_id`

#### Scenario: A2A

- **WHEN** ctx 含 `caller_agent_id`（Service Token 写入）
- **AND** 无 user_id / api_token_id
- **THEN** caller = `"agent:" + caller_agent_id`

#### Scenario: 都没有

- **WHEN** ctx 不含上述任一字段
- **THEN** 返回 error，中间件返回 403 `caller_unknown`

### Requirement: Redis 计数器 TTL

系统 SHALL 在所有计数器写入后通过 EXPIRE / EXPIREAT 设置 TTL，避免 key 悬空。

#### Scenario: RPM 65 秒 TTL

- **WHEN** INCR `quota:{agent_id}:rpm:{yyyymmddhhmm}`
- **THEN** EXPIRE 65 秒（覆盖 1 分钟自然窗口 + 缓冲）

#### Scenario: 每日 25 小时 TTL

- **WHEN** INCR `quota:{agent_id}:user:{caller}:d:{yyyymmdd}`
- **THEN** EXPIRE 25 小时（跨夜兼容）

#### Scenario: 每小时 65 分钟 TTL

- **WHEN** INCR 小时 key
- **THEN** EXPIRE 65 分钟

#### Scenario: Token 窗口 EXPIREAT 自然边界

- **WHEN** IncrTokens 操作 `quota:{agent_id}:tokens:{window}`
- **THEN** EXPIREAT 设置为窗口自然边界（day→次日 00:00:00, week→下周一, month→次月 1 日）
- **AND** 使用 UTC 计算（统一时区）

### Requirement: Token 核账触发条件

系统 SHALL 在 Worker 完成 run 后通过 Reconciler 修正 Token 计数：success delta 修正、失败全回滚、沙盒/评估跳过。

#### Scenario: success 修正 delta

- **WHEN** run.status = success 且 metadata_json.sandbox != true 且 metadata_json.eval != true
- **THEN** delta = run.TotalTokens - metadata_json.token_preallocated
- **AND** IncrTokens(agent_id, window, delta)（delta 可为负数）

#### Scenario: failed / cancelled / timeout 全回滚

- **WHEN** run.status ∈ {failed, cancelled, timeout}
- **THEN** DecrTokens(agent_id, window, preallocated)
- **AND** 真实 Token 仍记入 runs.total_tokens（历史用）

#### Scenario: 沙盒 / 评估跳过

- **WHEN** metadata_json.sandbox = true 或 metadata_json.eval = true
- **THEN** Reconciler 直接 return
- **AND** Gateway 中间件也已跳过这些 run 的扣减（沙盒走专门路径，eval 走专门路径）

#### Scenario: 核账失败容忍

- **WHEN** Reconciler 调 Redis 失败
- **THEN** metric `agent_quota_redis_errors_total{operation="reconcile"}` +1
- **AND** `slog.Warn("token_reconcile_failed", run_id, err)`
- **AND** 不阻塞 Worker 主流程

### Requirement: 软限模式

系统 SHALL 在 soft_limit=true 时不拒绝请求，仅记录指标与 run_events，用于灰度观察真实流量。

#### Scenario: 软限触达

- **WHEN** soft_limit=true 且任一维度超限
- **THEN** 中间件 c.Set("quota_warn_dimensions", []string{...超限维度名})
- **AND** Counter `agent_quota_breach_total{agent_id, dimension}` +1
- **AND** c.Next() 不返回 429

#### Scenario: 软限 run_events 记录

- **WHEN** Worker 完成 run 且 metadata_json.quota_warn_dimensions 非空
- **THEN** INSERT run_events 一行 event_type='quota_warn'
- **AND** payload 含 `{dimensions: [...], limit: ..., observed: ...}`

#### Scenario: 软限不影响 Token 核算

- **WHEN** soft_limit=true 且 Token 维度超限
- **THEN** Token 仍 INCRBY（用于真实用量统计）
- **AND** Reconciler 正常运行

### Requirement: 配额管理 API

系统 SHALL 提供 quota CRUD 与用量查询 API，仅 Agent Admin 或 Team Owner 可写。

#### Scenario: GET 配置

- **WHEN** Agent Admin/Write/Read GET `/api/agents/{name}/quota`
- **THEN** 返回 agent_quotas 行或 `{enabled: false, ...defaults}` 无配置时

#### Scenario: PUT 更新

- **WHEN** Agent Admin PUT `/api/agents/{name}/quota` 提交合法 body
- **THEN** UPSERT agent_quotas，updated_by=当前 user_id
- **AND** 写 `slog.Info("quota_updated", agent_id, operator)` 审计
- **AND** Invalidate LRU 缓存

#### Scenario: DELETE 重置

- **WHEN** Agent Admin DELETE `/api/agents/{name}/quota`
- **THEN** DELETE agent_quotas 行
- **AND** 写审计日志
- **AND** Agent 恢复无限制

#### Scenario: GET usage 实时用量

- **WHEN** Agent Read+ GET `/api/agents/{name}/quota/usage`
- **THEN** Gateway 从 Redis 读取：
  - 当前窗口 token 用量
  - 当前分钟 RPM
  - top callers（SCAN `quota:{agent_id}:user:*:d:{today}` 取前 20）
- **AND** 返回结构化 JSON

#### Scenario: GET history 历史曲线

- **WHEN** Agent Read+ GET `/api/agents/{name}/quota/history?days=7`
- **THEN** 从 runs 表按 date_trunc('day') 聚合
- **AND** 排除 sandbox / eval run
- **AND** 返回时间序列 `[{day, requests, tokens}]`

### Requirement: callback 端点 IP 限流

系统 SHALL 在 `/api/v1/callbacks/mcp/*` 路由组应用基于 IP 的固定 RPM 限流（默认 60 req/min/IP），不依赖 agent_quotas。

#### Scenario: IP 维度 key

- **WHEN** callback 请求到达
- **THEN** key = `callback:rpm:{client_ip}:{yyyymmddhhmm}`
- **AND** INCR + EXPIRE 65s
- **AND** count > callback_ip_rpm_limit → 429 + Retry-After 60

#### Scenario: 健康 callback 不被影响

- **WHEN** 单 MCP server 60 req/min 以内
- **THEN** 不触发限流

### Requirement: 替换占位中间件

系统 SHALL 在本 proposal 部署后用真实 QuotaMiddleware 替换 `add-agent-external-api` 与 `add-async-mcp-callback` 中的占位中间件。

#### Scenario: 外部 API 路由升级

- **GIVEN** add-agent-external-api 注册了 `v1.Use(rateLimit.Middleware())` 占位
- **WHEN** 本 proposal 部署
- **THEN** 占位被替换为 `QuotaMiddleware(qs, rc)`
- **AND** 路由 URL 不变

#### Scenario: callback 路由升级

- **GIVEN** add-async-mcp-callback 注册了 callback 路由组的占位
- **WHEN** 本 proposal 部署
- **THEN** 占位被替换为 IP 维度限流中间件

### Requirement: Redis 不可用降级

系统 SHALL 在 Redis 不可达时按"失败-放行"策略，记录 ERROR 与 metric 告警。

#### Scenario: 中间件 Redis 失败

- **WHEN** QuotaMiddleware 任意 Redis 调用 error
- **THEN** 写 `slog.Error("quota_redis_error", agent_id, op, err)`
- **AND** metric `agent_quota_redis_errors_total{operation}` +1
- **AND** c.Next() 放行（不返回 429）
- **AND** 不写 token_preallocated（避免 Worker 核账写错）

#### Scenario: 监控告警

- **GIVEN** Phase 10 监控告警规则
- **WHEN** `agent_quota_redis_errors_total` 1 分钟增长 > 100
- **THEN** P1 告警：限流降级，可能超额调用

### Requirement: Quota 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

#### Scenario: 指标清单

- **WHEN** 中间件 / Reconciler 启动
- **THEN** 注册：
  - `agent_quota_breach_total{agent_id, dimension}` (Counter) — dimension ∈ {rpm, user_daily, user_hourly, tokens}
  - `agent_quota_tokens_used{agent_id, window}` (Gauge)
  - `agent_quota_rpm_current{agent_id}` (Gauge)
  - `agent_quota_check_duration_seconds` (Histogram)
  - `agent_quota_redis_errors_total{operation}` (Counter)
- **AND** agent_id 高基数（< 1000 Agent 可接受）

### Requirement: 错误码

系统 SHALL 在配额子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** 配额限制触发
- **THEN** 错误码 ∈ 下列集合：
  - `quota_exceeded` (429) — 通用
  - `rpm_exceeded` (429)
  - `user_quota_exceeded` (429)
  - `tokens_exceeded` (429)
  - `caller_unknown` (403)
- **AND** 响应 body 含 `error, dimension, limit, retry_after_seconds, message` 字段
