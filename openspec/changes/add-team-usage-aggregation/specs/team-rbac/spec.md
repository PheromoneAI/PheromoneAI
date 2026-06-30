## ADDED Requirements

### Requirement: Team 用量端点

系统 SHALL 提供 `GET /api/teams/{tid}/usage`（JWT 鉴权，Team Member 以上可看）端点，返回该 Team 下所有未软删 Agent 的用量聚合数据，供工作空间用量页展示。

#### Scenario: 成功返回用量聚合

- **WHEN** 已登录 Team Member（含 admin/owner）GET `/api/teams/{tid}/usage`
- **THEN** 返回 200，body 含：
  - `total_calls`：窗口内 team 下所有 agent 的 runs 总数
  - `total_tokens`：窗口内 total_tokens 求和
  - `window_days`：聚合时间窗（默认 30）
  - `agents`：数组，每项含 `agent_id`、`name`、`calls`、`total_tokens`、`rpm_current`、`quota_limit`（按 calls 降序）
  - `trend`：数组，每项含 `date`、`calls`、`total_tokens`（按天，最近 30 天）

#### Scenario: 空 Team 返回空结构

- **WHEN** Team 下无未软删 Agent
- **THEN** 返回 200，`total_calls: 0, total_tokens: 0, agents: [], trend: []`（非 404）

#### Scenario: 权限不足

- **WHEN** 非 Team 成员 GET `/api/teams/{tid}/usage`
- **THEN** RBAC 返回 403 `team_role_denied`

#### Scenario: 聚合来源

- **GIVEN** 用量聚合数据源
- **THEN** calls/tokens/trend 来自 `runs` 表按 team 下 agent_id 聚合
- **AND** rpm_current 来自 Redis 实时计数器（按 agent key MGET 批量读取）
- **AND** quota_limit 来自 `agent_quotas` 表（按 agent_id 批量查）
