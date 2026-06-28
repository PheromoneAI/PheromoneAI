# Spec Delta: a2a-protocol

## ADDED Requirements

### Requirement: A2A Session GC CronJob

系统 SHALL 提供 `a2a_session_gc` cronjob 每日扫描 30 天未更新的 A2A session，清理对应 checkpoints 表行（runs 保留作为审计）。

#### Scenario: 候选扫描

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
SELECT DISTINCT thread_id
FROM runs
WHERE metadata_json->>'a2a_task' = 'true'
  AND thread_id LIKE 'a2a-session-%'
  AND updated_at < NOW() - INTERVAL '30 days'
LIMIT 1000;
```

#### Scenario: 清理 checkpoints

- **WHEN** 对每个 thread_id
- **THEN** DELETE FROM checkpoints WHERE id = $1
- **AND** metric `cronjob_a2a_sessions_cleared_total` += 1

#### Scenario: 不删 runs

- **GIVEN** runs 保留作为审计
- **WHEN** cronjob 清理 A2A session
- **THEN** SHALL NOT 删除 runs 表行
- **AND** runs 行由 agent_purge 在更长生命周期内清理

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"30 2 * * *"`（每日凌晨 2:30）
