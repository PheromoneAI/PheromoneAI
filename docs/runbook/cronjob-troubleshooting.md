# CronJob 故障排查

pheromoneai cronjobs binary 的 7 个定时任务故障排查指南。任务定义见 `docs/operations.md` CronJobs 段。

## 任务失败（K8s Job failed / exit 1）

cronjobs binary 任务错误时 exit 1，K8s 标记 Job 失败。

### 排查步骤

1. **查 Job 日志**：`kubectl logs job/<cronjob-name>-<schedule-timestamp> -n pheromoneai`
   - 日志含 `cronjob failed task=<name> error=<...>` 行，error 描述根因。
2. **查 exit code**：
   - exit 1 = 任务错误（store SQL 失败、事务回滚等）→ 看日志 error
   - exit 2 = config/flag 错误（`-task` 未传、config invalid）→ 看 stderr
   - exit 0 = 成功或 skipped（advisory lock 未拿到，正常）
3. **查指标**：`cronjob_runs_total{task="<name>",status="error"}` 是否在涨。

### 常见错误

| error 关键词 | 根因 | 处理 |
|------|------|------|
| `purge agent <id>: ...` | agent_purge 事务中某步 DELETE 失败 | 查 PG 连接、外键约束；下次 cronjob 重试（幂等） |
| `select purgeable agents: ...` | SelectPurgeableAgents 查询失败 | PG 可达性、`agents.deleted_at` 索引 |
| `pg_try_advisory_lock: ...` | Advisory Lock 获取失败 | PG 连接池打满？查 `pg_stat_activity` |
| `delete checkpoint for session <id>` | a2a_session_gc 删 checkpoint 失败 | `checkpoints` 表可达性 |

## skipped 比例高

`cronjob_runs_total{status="skipped"}` 持续高（>50%）说明 advisory lock 总被别人持有：

- **调度重叠**：任务跑得比 schedule 间隔长（如 agent_purge 数据量大跑超 1 分钟但 worker_heartbeat 每分钟调度）。检查 `cronjob_duration_seconds` p99 是否接近 schedule 间隔。
- **多副本并发**：`concurrencyPolicy: Forbid` 未生效或 K8s 调度多副本。`kubectl get cronjob` 确认 `concurrencyPolicy`。
- **锁泄漏**：某副本拿到锁后崩溃未释放。PG advisory lock 是会话级，连接断开自动释放——若 `pg_stat_activity` 有长 idle 连接持有锁，手动 `pg_terminate_backend(pid)`。

> skipped 偶发正常（多副本竞争的预期行为，至多一个执行）。持续高比例才需排查。

## worker_heartbeat_timeout 重置过多

`cronjob_runs_reset_total` 持续高说明大量 running run 心跳超时：

- Worker 实例崩溃/重启频繁 → 查 Worker pod 重启次数、OOMKilled。
- Worker 心跳间隔配置错误（`worker.heartbeat_interval_seconds` > 30s 阈值）→ 确认 config。
- PG 连接池打满，心跳 UPDATE 慢 → 查 `pg_pool_stats`、`worker_concurrency_in_use`。

## agent_purge / team_purge 不清理

- **Agent 软删不足 30 天**：`SELECT agent_id, deleted_at FROM agents WHERE deleted_at IS NOT NULL` 确认 `deleted_at < NOW() - INTERVAL '30 days'`。
- **team_purge 跳过**：Team 下还有未软删/未 purge 的 agents（NOT EXISTS 保护）。先确认 `agent_purge` 已跑（04:00 在 04:15 之前），且该 Team 的 agents 都已软删 30 天 + 被 agent_purge 清掉。
- **级联清理不完整**：agent_purge 在单事务内删 run_events→runs→agent_memories→agents，任一失败回滚。查日志 `agent_purged` 行确认成功数。

## memory_vector_dedup 跑得慢

每 (uid,agent_id) 组 O(n²) 两两比较。若某组 fact 数 > 100（memory_retention 上限失效）：

- 确认 `memory_retention` 任务先跑（03:00 在 03:30 之前）把每组压到 100 以内。
- `memory_max_per_user_agent` 配置是否被改大。
- 长期优化：HNSW 索引 + 近似最近邻（design.md 备注，待 monitoring proposal 10K+ fact rows 后落地）。

## 手动触发任务

K8s CronJob 可手动触发（不等 schedule）：

```bash
# 创建一个一次性 Job 从 CronJob 模板
kubectl create job --from=cronjob/pheromoneai-agent-purge manual-agent-purge -n pheromoneai

# 或本地直跑（需 config + PG/Redis 可达）
./bin/cronjobs -task=agent_purge --config configs/default.yaml
./bin/cronjobs -all --config configs/default.yaml  # 跑全部（开发用）
```

## Pushgateway 指标缺失

`cronjobs.pushgateway_url` 配置错误或 Pushgateway 不可达 → 指标不 push（WARN 日志 `pushgateway push failed`，不影响 exit code）。

- 确认 `cronjobs.pushgateway_url` 指向可达的 Pushgateway Service。
- Pushgateway 是短任务指标的唯一来源（cronjobs 跑完退出，Prometheus 抓取窗口可能错过）。
- Pushgateway 本身是单点 → K8s Deployment 多副本 + Service。
