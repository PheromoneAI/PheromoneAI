# Spec Delta: worker-eino

## ADDED Requirements

### Requirement: Worker 心跳超时巡检 CronJob 实现

系统 SHALL 提供 `worker_heartbeat_timeout` cronjob 每分钟扫描 running 状态超时 30 秒的 run 重置为 pending，确保失联 Worker 持有的任务能被其他 Worker 接管。

#### Scenario: 扫描 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
UPDATE runs
SET status = 'pending', worker_id = NULL, last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - INTERVAL '30 seconds'
RETURNING run_id;
```
- **AND** 影响行数计入 metric `cronjob_runs_reset_total`

#### Scenario: 不重置 interrupted 状态

- **WHEN** run.status = 'interrupted'（用户已 cancel）
- **THEN** SHALL NOT 重置
- **AND** 等 Worker 兜底心跳通道完成 cancel 处理

#### Scenario: 阈值可配

- **WHEN** `config.cronjobs.worker_heartbeat_timeout_seconds` 设为 60
- **THEN** SQL `INTERVAL` 替换为 '60 seconds'

#### Scenario: Advisory Lock 防并发

- **WHEN** 多 cronjob 副本同时启动
- **THEN** 仅一个能拿到 `pg_try_advisory_lock(1001)` 跑任务
- **AND** 其他 instance 立即 exit 0 + metric `cronjob_runs_total{task=worker_heartbeat_timeout, status=skipped}` +1

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"* * * * *"`（每分钟）
- **AND** concurrencyPolicy=Forbid

### Requirement: CronJob Leader Election 通用模式

系统 SHALL 通过 `WithAdvisoryLock(ctx, db, lockID, fn)` helper 实现单实例运行保证，每任务一个固定 lockID。

#### Scenario: helper 签名

- **GIVEN** `internal/cronjobs/leader.go`
- **THEN** 提供：
```go
func WithAdvisoryLock(ctx, db, lockID int64, fn func() error) error
```

#### Scenario: 拿锁成功

- **WHEN** `pg_try_advisory_lock(lockID)` 返回 true
- **THEN** 执行 fn
- **AND** fn 完成后调 `pg_advisory_unlock(lockID)`
- **AND** 返回 fn 的 error

#### Scenario: 拿锁失败

- **WHEN** 返回 false（已被别 instance 持有）
- **THEN** WithAdvisoryLock 立即返回 nil
- **AND** 调用方 main exit 0
