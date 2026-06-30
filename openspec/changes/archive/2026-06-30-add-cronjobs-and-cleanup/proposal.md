# Change: CronJobs 与定时清理

## Why

整个系统散布着多个"定时巡检 / 清理"任务，分别在以下 spec 中提及：

- `worker-eino`：心跳超时巡检（30s 阈值，重置 running run 为 pending）
- `agent-platform`：软删 Agent 30 天物理清理
- `team-rbac`：软删 Team 30 天物理清理（CASCADE）
- `memory-system`：fact 数量上限淘汰 + 时效淘汰 + 第二层向量去重
- `eval-panel`：分享链接过期 7 天后物理删除
- `a2a-protocol`：A2A session 30 天未更新清理 checkpoint
- `async-callback`：（运行时取消，不需要 cronjob）
- `redis-streambridge`：（Redis TTL 自动清理，不需要 cronjob）

本 proposal 把它们统一到 `cmd/cronjobs/main.go`，作为单独二进制运行（K8s CronJob 调度）。每个任务幂等可重入、单实例 leadership（Advisory Lock）+ 监控指标。

## What Changes

- 新增 `cmd/cronjobs/main.go`：调度 6 个清理任务
- 新增 `internal/cronjobs` 包：
  - `worker_heartbeat_timeout.go` — 每分钟跑
  - `agent_purge.go` — 每日跑
  - `team_purge.go` — 每日跑
  - `memory_retention.go` — 每日跑（fact 上限 + 时效）
  - `memory_vector_dedup.go` — 每日跑（第二层去重）
  - `eval_share_cleanup.go` — 每日跑
  - `a2a_session_gc.go` — 每日跑
- 通过 PG Advisory Lock 实现 leader election（避免多 CronJob 副本并发跑同一任务）
- 每个任务幂等可重入：
  - 使用 `WHERE`-加锁查询而非全表扫描
  - 批量处理 1000 行/批次，避免单事务过大
- K8s CronJob YAML 模板（add-monitoring-and-helm 接管 Helm chart 装配）
- 7 个 Prometheus 指标（每任务一组 success / error / duration）

## Impact

- 影响 spec：
  - `worker-eino` ADDED Requirements（心跳超时巡检 cronjob 实现）
  - `memory-system` ADDED Requirements（fact retention cronjob + vector dedup cronjob）
  - `agent-platform` ADDED Requirements（agent / team 物理清理 cronjob）
  - `a2a-protocol` ADDED Requirements（A2A session GC cronjob）
  - `eval-panel` ADDED Requirements（分享链接清理 cronjob）
- 影响代码：
  - 新建 `cmd/cronjobs/main.go`
  - 新建 `internal/cronjobs/*.go`（7 个任务）
  - 新建 `internal/store/pg/queries/cronjobs.sql`
  - 修改 `internal/config/schema.go`：增 `cronjobs` 段

## Dependencies

- 几乎所有前面的 Phase（清理对象需先存在）
- `bootstrap-postgres-and-redis`（Advisory Lock）

## Non-goals

- 不实现 K8s CronJob YAML 完整 Helm chart（由 `add-monitoring-and-helm`）
- 不实现"任务运行历史 UI"（v0.2 可加监控面板）
- 不实现"任务手工触发"端点（用 K8s `kubectl create job --from=cronjob` 触发）
- 不实现 audit 表（操作日志走 slog）
- 不实现"恢复软删 Agent / Team"端点（v0.2 视需要加）
