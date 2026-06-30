## ADDED Requirements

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
