# Spec Delta: memory-system

## ADDED Requirements

### Requirement: Memory 数量与时效淘汰 CronJob

系统 SHALL 提供 `memory_retention` cronjob 每日扫描超过 max_per_user_agent 上限或超 days 未访问且 confidence 低的 fact 物理删除。

#### Scenario: 数量上限淘汰 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM agent_memories
WHERE id IN (
    SELECT id FROM (
        SELECT id, ROW_NUMBER() OVER (
            PARTITION BY uid, agent_id
            ORDER BY confidence DESC, last_accessed_at DESC NULLS LAST
        ) AS rn
        FROM agent_memories
        WHERE memory_type = 'fact'
    ) ranked
    WHERE rn > $1
)
RETURNING id;
```
- **AND** $1 = `config.cronjobs.memory_max_per_user_agent`（默认 100）
- **AND** metric `cronjob_memories_pruned_total{reason="count"}` += 影响行数

#### Scenario: 时效淘汰

- **WHEN** 数量淘汰后
- **THEN** 执行：
```sql
DELETE FROM agent_memories
WHERE memory_type = 'fact'
  AND confidence < 0.7
  AND ((last_accessed_at IS NOT NULL AND last_accessed_at < NOW() - INTERVAL '90 days')
       OR (last_accessed_at IS NULL AND created_at < NOW() - INTERVAL '90 days'))
RETURNING id;
```
- **AND** metric `cronjob_memories_pruned_total{reason="age"}` += 影响行数

#### Scenario: 显式过期

- **WHEN** 任务最后
- **THEN** 执行：
```sql
DELETE FROM agent_memories WHERE expires_at IS NOT NULL AND expires_at < NOW();
```
- **AND** metric `cronjob_memories_pruned_total{reason="explicit"}` += 影响行数

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 3 * * *"`（每日凌晨 3 点）

### Requirement: Memory 向量去重 CronJob

系统 SHALL 提供 `memory_vector_dedup` cronjob 每日扫描每 (uid, agent_id) 的 fact，两两计算 cosine similarity > 0.95 时保留 confidence 高的，删除低的。

#### Scenario: 流程

- **WHEN** cronjob 触发
- **THEN** 依序：
  1. SELECT DISTINCT uid, agent_id FROM agent_memories WHERE memory_type='fact'
  2. 对每对 (uid, agent_id)：
     - SELECT id, embedding, confidence FROM agent_memories WHERE uid=? AND agent_id=? AND memory_type='fact'
     - 两两计算 cosine similarity
     - similarity > 0.95 → DELETE 较低 confidence 那条
- **AND** metric `cronjob_memory_dedup_removed_total` += 总删除数

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.memory_vector_dedup_threshold` 设为 0.92
- **THEN** 改用此阈值

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"30 3 * * *"`（每日凌晨 3:30，在 memory_retention 之后）
