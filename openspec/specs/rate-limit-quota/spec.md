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
