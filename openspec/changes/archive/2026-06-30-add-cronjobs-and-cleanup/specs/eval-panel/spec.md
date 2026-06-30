# Spec Delta: eval-panel

## ADDED Requirements

### Requirement: Eval 分享链接清理 CronJob

系统 SHALL 提供 `eval_share_cleanup` cronjob 每日扫描 expires_at < NOW() - INTERVAL '7 days' 的分享链接物理删除，过期后保留 7 天用于审计。

#### Scenario: 清理 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM eval_share_links
WHERE expires_at < NOW() - INTERVAL '7 days'
RETURNING token;
```
- **AND** 影响行数计入 metric `cronjob_share_links_purged_total`

#### Scenario: 保留期可配

- **WHEN** `config.cronjobs.share_link_purge_after_days` 设为 14
- **THEN** SQL INTERVAL 替换

#### Scenario: 已过期但未到清理期

- **WHEN** expires_at 已过去但不足 7 天
- **THEN** SHALL NOT 删除
- **AND** 分享访问端点仍按 410 expired 返回（不返回报告内容）

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 2 * * *"`（每日凌晨 2 点）
