# Spec Delta: agent-platform

## ADDED Requirements

### Requirement: Agent 物理清理 CronJob

系统 SHALL 提供 `agent_purge` cronjob 每日扫描 30 天前软删 Agent 并物理删除（含所有关联表），单事务级联。

#### Scenario: 扫描候选

- **WHEN** cronjob 触发
- **THEN** SELECT agent_id FROM agents WHERE deleted_at < NOW() - INTERVAL '30 days' LIMIT 1000

#### Scenario: 级联删除事务

- **WHEN** 对每个候选 agent_id
- **THEN** 在单事务内依序：
  1. DELETE FROM run_events WHERE run_id IN (SELECT run_id FROM runs WHERE agent_id=$1)
  2. DELETE FROM runs WHERE agent_id=$1
  3. DELETE FROM agent_memories WHERE agent_id=$1
  4. DELETE FROM agent_api_tokens WHERE agent_id=$1
  5. DELETE FROM agent_skills WHERE agent_id=$1
  6. DELETE FROM agent_mcp_servers WHERE agent_id=$1
  7. DELETE FROM agent_members WHERE agent_id=$1
  8. DELETE FROM agent_quotas WHERE agent_id=$1
  9. DELETE FROM agents WHERE agent_id=$1

#### Scenario: 审计日志

- **WHEN** 每个 Agent 物理删除完成
- **THEN** `slog.Warn("agent_purged", agent_id, removed_runs_count, removed_memories_count)`
- **AND** metric `cronjob_agents_purged_total` += 1

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.agent_purge_after_days` 设为 60
- **THEN** SQL INTERVAL 替换为 '60 days'

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 4 * * *"`（每日凌晨 4 点）

### Requirement: Team 物理清理 CronJob

系统 SHALL 提供 `team_purge` cronjob 每日扫描 30 天前软删 Team 物理删除（CASCADE 自动清 team_members）；前提是 Team 下无未软删 Agent（由 agent_purge 先跑保证）。

#### Scenario: 扫描 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM teams
WHERE deleted_at < NOW() - INTERVAL '30 days'
  AND NOT EXISTS (SELECT 1 FROM agents WHERE agents.team_id = teams.team_id)
RETURNING team_id;
```
- **AND** 影响行数计入 metric `cronjob_teams_purged_total`

#### Scenario: agents 行存在保护

- **WHEN** 某 Team 软删超 30 天但其下仍有 agents 行（未被 agent_purge 物理清）
- **THEN** SQL NOT EXISTS 命中 → 不删除
- **AND** 等下一次 cronjob 重试

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"15 4 * * *"`（每日凌晨 4:15，agent_purge 之后）
