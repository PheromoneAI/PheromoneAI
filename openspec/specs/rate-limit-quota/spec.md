# rate-limit-quota Specification

## Purpose

Agent 级 API 限流与配额管理。Team 管理员在 Agent 详情页配置 4 个维度限制：
- **总 Token**：按月/周/日累计 Token 上限
- **每用户每日**：调用次数
- **每用户每小时**：调用次数
- **RPM**：Agent 整体每分钟请求数

配额检查由 Gateway 中间件完成，Redis 做实时计数。Token 维度走"预占 + 核账"机制（Worker 完成后修正预占值）。触达限流返回 429 + 标准 `X-RateLimit-*` 响应头。

详细背景见 `docs/design/17-rate-limit-quota.md`。
## Requirements
### Requirement: agent_quotas 配置表

系统 SHALL 使用 `agent_quotas` 表存储每 Agent 的配额配置，仅 Agent Admin 或 Team Owner 可修改。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| agent_id | VARCHAR(64) | 是 | PK，外键 ON DELETE CASCADE |
| total_tokens_limit | BIGINT | 否 | Token 总量上限，NULL/0 = 不限 |
| total_tokens_window | VARCHAR(16) | 否 | `day` / `week` / `month`，默认 `month` |
| per_user_daily_limit | INTEGER | 否 | 每用户每日次数 |
| per_user_hourly_limit | INTEGER | 否 | 每用户每小时次数 |
| rpm_limit | INTEGER | 否 | 每分钟请求数 |
| soft_limit | BOOLEAN | 否 | 默认 FALSE。TRUE = 仅告警不拒绝 |
| enabled | BOOLEAN | 是 | 默认 TRUE |
| updated_by | VARCHAR(64) | 否 | 上次修改人 |
| created_at / updated_at | TIMESTAMPTZ | — | 时间戳 |

#### Scenario: 缺省配额

- **WHEN** 某 Agent 在 `agent_quotas` 无行 或 `enabled=FALSE`
- **THEN** 配额中间件直接放行，不做任何检查
- **AND** Token 维度不入 Redis 计数

#### Scenario: 部分维度配置

- **WHEN** 仅配置 `per_user_daily_limit=100`，其他字段 NULL
- **THEN** 中间件仅检查每用户每日维度
- **AND** Token、RPM、每小时不做限制

---

### Requirement: Redis 计数器设计

系统 SHALL 在 Redis 中按以下 key 模板存储实时计数器，TTL 自然滚动避免悬空。

| 维度 | Key 模板 | TTL |
|------|---------|-----|
| Token 总量 | `quota:{agent_id}:tokens:{window}` | 窗口到期（用 EXPIREAT 对齐自然周期边界） |
| 每用户每日 | `quota:{agent_id}:user:{caller}:d:{yyyymmdd}` | 25 小时 |
| 每用户每小时 | `quota:{agent_id}:user:{caller}:h:{yyyymmddhh}` | 65 分钟 |
| RPM | `quota:{agent_id}:rpm:{yyyymmddhhmm}` | 65 秒 |

所有 key 均为 String 类型，使用 INCR / INCRBY / DECRBY 原子操作。

#### Scenario: caller 解析规则

- **WHEN** 中间件确定 `{caller}` 字段
- **THEN** 按来源依优先级：
  1. API Token 调用（Bearer 或 AK/SK）：`token:{agent_api_tokens.id}`
  2. B 端 Web 调用：`user:{user_id}`
  3. C 端 IM 渠道调用：`uid:{uid}`
  4. A2A 调用：`agent:{caller_agent_id}`
- **AND** 不识别时拒绝放行，错误码 `caller_unknown`

#### Scenario: TTL 自动滚动

- **WHEN** 每日计数 key 在 23:59 仍存在
- **THEN** 隔日新 key（新日期串）自动产生
- **AND** 旧 key 在 25h TTL 后被 Redis 自动清理
- **AND** 不需要 CronJob 清理计数 key

---

### Requirement: Gateway 限流中间件

系统 SHALL 在 Gateway 的 `/api/v1/agents/{id}/runs/*` 端点前置 `QuotaMiddleware`，按顺序检查 RPM → 每用户窗口 → Token 预占。

#### Scenario: RPM 检查

- **WHEN** 请求到达中间件，`rpm_limit > 0`
- **THEN**：
  1. `INCR quota:{agent_id}:rpm:{yyyymmddhhmm}` 拿到 `cnt`
  2. `EXPIRE` 设置 65s（避免悬空）
  3. `cnt > rpm_limit` 则返回 429，错误码 `rpm_exceeded`，`Retry-After: 60`

#### Scenario: 每用户每日/每小时检查

- **WHEN** 请求到达，`per_user_daily_limit > 0` 或 `per_user_hourly_limit > 0`
- **THEN** 对每个开启的维度：
  - INCR 对应 key
  - 触达上限则返回 429，错误码 `user_quota_exceeded`，`Retry-After` 按窗口剩余秒数

#### Scenario: Token 预占

- **WHEN** 请求到达，`total_tokens_limit > 0`
- **THEN** 中间件：
  1. 估算 input tokens（按消息字符数粗估，或固定保守值 1000）
  2. `INCRBY quota:{agent_id}:tokens:{window} {estimated}` 拿到 `cnt`
  3. `cnt > total_tokens_limit` → `DECRBY` 回滚预占 → 返回 429，错误码 `tokens_exceeded`
  4. 未超限则放行，把 `token_preallocated = estimated` 写入请求 context

#### Scenario: 全部通过

- **WHEN** 所有维度检查通过
- **THEN** 中间件调用 `c.Next()` 让后续 handler 处理
- **AND** 在响应头加入：`X-RateLimit-Remaining`（剩余配额）、`X-RateLimit-Limit`、`X-RateLimit-Reset`

---

### Requirement: Worker Token 核账

系统 SHALL 在 Worker 完成 run 后用真实 `total_tokens` 修正 Gateway 预占的值，避免长期偏差。

#### Scenario: 核账逻辑

- **WHEN** Worker 完成一个 run 进入终态 success
- **AND** Agent 配置了 `total_tokens_limit > 0`
- **THEN** Worker：
  1. 从 `runs.metadata_json.token_preallocated` 拿到预占值（Gateway 写入）
  2. 计算 `delta = run.TotalTokens - preallocated`
  3. `INCRBY quota:{agent_id}:tokens:{window} {delta}`（delta 可为负数）

#### Scenario: 失败/取消的回滚

- **WHEN** run 进入 failed / cancelled / timeout
- **THEN** Worker 回滚整个预占：`DECRBY ... {preallocated}`
- **AND** 真实 Token 消耗记入 `runs.total_tokens`（用于历史统计），但不计入 Redis 计数器

#### Scenario: 评估 run 不参与配额

- **WHEN** run 的 `metadata_json.eval=true` 或 `metadata_json.sandbox=true`
- **THEN** Worker 跳过 Token 核账
- **AND** Gateway 中间件也跳过该 run 的配额扣减

---

### Requirement: 触达限流响应

系统 SHALL 在触达限流时返回 HTTP 429，附带规范的响应头与 JSON body。

#### Scenario: 响应头

- **WHEN** 任一维度超限
- **THEN** 响应头包含：
  - `X-RateLimit-Limit: {limit}`
  - `X-RateLimit-Remaining: 0`
  - `X-RateLimit-Reset: {unix_seconds}`（窗口重置时间）
  - `Retry-After: {seconds}`

#### Scenario: 响应 body

- **WHEN** 任一维度超限
- **THEN** body 形如：
```json
{
  "error": "quota_exceeded",
  "dimension": "per_user_hourly",
  "limit": 100,
  "retry_after_seconds": 45,
  "message": "您对该 Agent 的小时调用上限已用尽，请稍后再试"
}
```

---

### Requirement: 软限流（告警模式）

系统 SHALL 在 `agent_quotas.soft_limit=true` 时不拒绝请求但触发告警与事件记录，用于灰度观察。

#### Scenario: 软限触达

- **WHEN** `soft_limit=true` 且任一维度超限
- **THEN** 中间件不返回 429，照常放行
- **AND** Counter `agent_quota_breach_total{agent_id, dimension}` 自增
- **AND** 在该 run 完成后 Worker 写一条 `run_events` 行，`event_type='quota_warn'`，payload 含超限维度

#### Scenario: 软限不影响 Token 核算

- **WHEN** 软限模式下 Token 维度超限
- **THEN** Token 仍记入 Redis 计数器（用于统计真实使用量）
- **AND** Worker 核账逻辑正常运行

---

### Requirement: 管理 API

系统 SHALL 提供以下 API 让 Agent Admin / Team Owner 管理配额配置和查看用量。

#### Scenario: 获取配额配置

- **WHEN** Agent Read 以上调用 `GET /api/agents/{name}/quota`
- **THEN** 返回 `agent_quotas` 行或 `{enabled: false, ...defaults}`（无配置时）

#### Scenario: 更新配额配置

- **WHEN** Agent Admin 或 Team Owner PUT `/api/agents/{name}/quota`，body 含限制字段
- **THEN** UPSERT `agent_quotas` 行
- **AND** `updated_by = 当前 user_id`
- **AND** 写审计日志

#### Scenario: 删除配额

- **WHEN** Agent Admin DELETE `/api/agents/{name}/quota`
- **THEN** DELETE 该 agent_id 的行
- **AND** Agent 恢复无限制

#### Scenario: 查看当前用量

- **WHEN** Agent Read 以上调用 `GET /api/agents/{name}/quota/usage`
- **THEN** 返回：
```json
{
  "agent_id": "agent-xxx",
  "window_start": "...",
  "window_end": "...",
  "metrics": {
    "total_tokens": {"used": 1245678, "limit": 5000000, "remaining": 3754322},
    "rpm_current": 12,
    "rpm_limit": 60,
    "top_callers": [
      {"caller": "uid:u_001", "daily_used": 87, "daily_limit": 100}
    ]
  }
}
```
- **AND** `top_callers` 从 Redis SCAN 取最近 N 个活跃 caller key

#### Scenario: 历史曲线

- **WHEN** Agent Read GET `/api/agents/{name}/quota/history?days=7`
- **THEN** 从 `runs` 表聚合最近 N 天的 Token / 请求数曲线
- **AND** 按天分桶返回时间序列数据

---

### Requirement: 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `agent_quota_breach_total` | Counter | agent_id, dimension | 限流触发次数（hard + soft） |
| `agent_quota_tokens_used` | Gauge | agent_id, window | 当前窗口 Token 用量 |
| `agent_quota_rpm_current` | Gauge | agent_id | 当前 RPM 实时值 |
| `agent_quota_check_duration_seconds` | Histogram | — | 中间件检查耗时 |
| `agent_quota_redis_errors_total` | Counter | operation | Redis 操作失败计数 |

#### Scenario: 指标采集

- **WHEN** 中间件检查触发 / Token 核账 / Redis 错误
- **THEN** 对应指标 SHALL 自增或观测

#### Scenario: 软限告警

- **WHEN** `agent_quota_breach_total{dimension=*}` 在 5 分钟内增长 > 10
- **THEN** 监控告警系统按 P2 告警
- **AND** 通过飞书/邮件通知 Agent 创建者（详见 `docs/design/14-monitoring-logging.md`）

---

### Requirement: Redis 不可用时的降级

系统 SHALL 在 Redis 不可达时按"失败-放行"策略避免影响主流程，但记录告警与失败计数。

#### Scenario: Redis 失败放行

- **WHEN** 中间件任何 Redis 操作失败
- **THEN** 记录 ERROR 日志 + Counter `agent_quota_redis_errors_total++`
- **AND** 放行请求（不拒绝用户）
- **AND** 该 run 不参与 Token 核算

#### Scenario: 降级期间监控告警

- **WHEN** `agent_quota_redis_errors_total` 在 1 分钟增长 > 100
- **THEN** 告警 P1：「限流降级，可能存在超额调用」
- **AND** 运维侧介入恢复 Redis

---

### Requirement: 前端集成

系统 SHALL 在 Agent 详情页"设置" Tab 提供配额管理 UI，在"日志" Tab 提供配额事件过滤。

#### Scenario: 配额配置面板

- **WHEN** Agent Admin 进入设置 Tab
- **THEN** UI 展示「使用配额」卡片：
  - 启用开关 + soft_limit 开关
  - 4 个维度输入框（Token 总量 / 每日 / 每小时 / RPM）
  - 「查看使用统计」按钮跳到用量页

#### Scenario: 日志页配额事件过滤

- **WHEN** Agent Read 进入日志 Tab，应用过滤 `event_type=quota_warn`
- **THEN** 列出所有触达限流的 run 记录
- **AND** 每行显示触达维度、超限值、caller 标识

---

### Requirement: A2A 和评估的特殊规则

系统 SHALL 对 A2A 调用和评估 run 应用特定的配额规则。

#### Scenario: A2A 内部调用按主调方计量

- **WHEN** Agent A 通过 a2a_call 调用 Agent B
- **THEN** caller 字段记为 `agent:{caller_agent_id}` = `agent:A`
- **AND** 对 Agent B 的配额扣减时按 Agent A 视为 caller
- **AND** Agent A 不额外占用自身配额（Agent A 收到主调请求时已计费过）

#### Scenario: 评估 run 不消耗配额

- **WHEN** run.metadata_json 含 `eval: true`
- **THEN** Gateway 中间件直接跳过所有配额检查
- **AND** Worker 不做 Token 核算

#### Scenario: 沙盒 run 不消耗配额

- **WHEN** run.metadata_json 含 `sandbox: true`
- **THEN** 与评估同样跳过配额检查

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

### Requirement: Team 维度用量聚合 store

系统 SHALL 在 store 层提供 team 维度的用量聚合方法，聚合 team 下所有未软删 Agent 的 runs 与 quota 数据。现有 `QuotaStore`/`AdminRunStore` 接口仅接受单个 agent 入参，需扩展 team 维度方法。

#### Scenario: GetTeamUsage 聚合 runs

- **GIVEN** `GetTeamUsage(ctx, teamID, windowDays)` 方法
- **WHEN** 查询 team 下 agents 的 runs 聚合
- **THEN** SHALL 先查 `agents WHERE team_id = $1 AND deleted_at IS NULL` 得 agent_id 列表
- **AND** SHALL 用一条聚合 SQL `SELECT agent_id, COUNT(*) AS calls, SUM(total_tokens) AS tokens FROM runs WHERE agent_id IN (...) AND created_at >= 窗口起 GROUP BY agent_id`
- **AND** 返回按 agent 分组的 calls/tokens

#### Scenario: GetTeamUsage 趋势时间序列

- **WHEN** 查询 team 用量趋势
- **THEN** SHALL 用 `date_trunc('day', created_at)` 按天聚合最近 windowDays 天
- **AND** 返回 `[{date, calls, total_tokens}]` 时间序列

#### Scenario: GetTeamUsage quota 实时数据

- **WHEN** 组装各 agent 的 rpm_current 与 quota_limit
- **THEN** rpm_current SHALL 从 Redis 计数器按 agent key 批量读取（MGET）
- **AND** quota_limit SHALL 从 `agent_quotas` 表 `WHERE agent_id IN (...)` 批量查

#### Scenario: team 无 agent

- **WHEN** team 下无未软删 agent
- **THEN** 返回空聚合（calls=0, tokens=0, agents=[], trend=[]），不报错

