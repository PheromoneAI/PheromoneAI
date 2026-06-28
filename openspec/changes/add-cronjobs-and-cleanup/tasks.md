# Tasks

## 1. cronjobs 主程序

- [ ] 1.1 `cmd/cronjobs/main.go`：
  - 加载 config + slog
  - 解析命令行参数 `-task=<name>`（K8s CronJob 单任务执行）
  - 或 `-all` 跑全部任务（开发用）
  - 启动指定任务，完成后 os.Exit(0)
- [ ] 1.2 任务清单（注册表）：
  - `worker_heartbeat_timeout`
  - `agent_purge`
  - `team_purge`
  - `memory_retention`
  - `memory_vector_dedup`
  - `eval_share_cleanup`
  - `a2a_session_gc`

## 2. Leader election

- [ ] 2.1 `internal/cronjobs/leader.go`：
```go
func WithAdvisoryLock(ctx, db, lockID int64, fn func() error) error
```
- [ ] 2.2 实现：
  - PG `SELECT pg_try_advisory_lock($1)`
  - 拿到 true → 跑 fn → 完成后 `pg_advisory_unlock`
  - 拿到 false → return nil（其他副本在跑）
- [ ] 2.3 每个任务一个固定 lock_id（如 worker_heartbeat=1001, agent_purge=1002, ...）

## 3. Worker 心跳超时

- [ ] 3.1 `internal/cronjobs/worker_heartbeat_timeout.go`：
```go
func Run(ctx, db) error
```
- [ ] 3.2 SQL：
```sql
UPDATE runs
SET status = 'pending', worker_id = NULL, last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - INTERVAL '30 seconds'
RETURNING run_id;
```
- [ ] 3.3 调度：每分钟一次（K8s CronJob `* * * * *`）
- [ ] 3.4 阈值 `worker.heartbeat_timeout_seconds`（默认 30，可配）
- [ ] 3.5 metric `cronjob_runs_reset_total` += 影响行数

## 4. Agent 物理清理

- [ ] 4.1 `internal/cronjobs/agent_purge.go`：
- [ ] 4.2 流程：
  1. SELECT agent_id FROM agents WHERE deleted_at < NOW() - INTERVAL '30 days' LIMIT 1000
  2. 对每个 agent_id 在事务内：
     - DELETE FROM runs WHERE agent_id=$1
     - DELETE FROM run_events WHERE run_id IN (SELECT run_id FROM runs ...)（先于删 runs）
     - DELETE FROM agent_memories WHERE agent_id=$1
     - DELETE FROM agent_api_tokens WHERE agent_id=$1
     - DELETE FROM agent_skills WHERE agent_id=$1
     - DELETE FROM agent_mcp_servers WHERE agent_id=$1
     - DELETE FROM agent_members WHERE agent_id=$1
     - DELETE FROM agent_quotas WHERE agent_id=$1
     - DELETE FROM agents WHERE agent_id=$1
- [ ] 4.3 调度：每日凌晨 4 点
- [ ] 4.4 metric `cronjob_agents_purged_total`
- [ ] 4.5 写审计日志：`slog.Warn("agent_purged", agent_id, removed_runs_count, ...)`

## 5. Team 物理清理

- [ ] 5.1 `internal/cronjobs/team_purge.go`：
- [ ] 5.2 SQL（依赖 team_members CASCADE，agents 应已先被 agent_purge 物理清）：
```sql
DELETE FROM teams
WHERE deleted_at < NOW() - INTERVAL '30 days'
  AND NOT EXISTS (SELECT 1 FROM agents WHERE agents.team_id = teams.team_id)
RETURNING team_id;
```
- [ ] 5.3 调度：每日凌晨 4 点（在 agent_purge 之后）
- [ ] 5.4 metric `cronjob_teams_purged_total`

## 6. Memory 数量/时效淘汰

- [ ] 6.1 `internal/cronjobs/memory_retention.go`：
- [ ] 6.2 数量上限淘汰：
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
    WHERE rn > $1  -- max_per_user_agent，默认 100
)
RETURNING id;
```
- [ ] 6.3 时效淘汰：
```sql
DELETE FROM agent_memories
WHERE memory_type = 'fact'
  AND confidence < 0.7
  AND (last_accessed_at < NOW() - INTERVAL '90 days' OR last_accessed_at IS NULL AND created_at < NOW() - INTERVAL '90 days')
RETURNING id;
```
- [ ] 6.4 显式过期：
```sql
DELETE FROM agent_memories WHERE expires_at < NOW()
```
- [ ] 6.5 调度：每日凌晨 3 点
- [ ] 6.6 metric `cronjob_memories_pruned_total{reason}` reason ∈ {count, age, explicit}

## 7. Memory 向量去重

- [ ] 7.1 `internal/cronjobs/memory_vector_dedup.go`：
- [ ] 7.2 流程：
  1. SELECT DISTINCT uid, agent_id FROM agent_memories WHERE memory_type='fact'
  2. 对每对 (uid, agent_id)：
     - SELECT * FROM agent_memories WHERE uid=$1 AND agent_id=$2 AND memory_type='fact'
     - 两两计算 cosine similarity（embedding <=> 操作符）
     - similarity > 0.95 → 保留 confidence 高，DELETE 低
- [ ] 7.3 调度：每日凌晨 3:30
- [ ] 7.4 metric `cronjob_memory_dedup_removed_total`
- [ ] 7.5 性能：每 (uid, agent_id) 平均 < 100 条 fact，两两比较 O(n²) 可接受；< 10ms / 用户

## 8. Eval 分享链接清理

- [ ] 8.1 `internal/cronjobs/eval_share_cleanup.go`：
- [ ] 8.2 SQL：
```sql
DELETE FROM eval_share_links
WHERE expires_at < NOW() - INTERVAL '7 days'
RETURNING token;
```
- [ ] 8.3 调度：每日凌晨 2 点
- [ ] 8.4 metric `cronjob_share_links_purged_total`

## 9. A2A session GC

- [ ] 9.1 `internal/cronjobs/a2a_session_gc.go`：
- [ ] 9.2 流程：
  1. SELECT DISTINCT thread_id FROM runs WHERE metadata_json->>'a2a_task'='true' AND thread_id LIKE 'a2a-session-%' AND updated_at < NOW() - INTERVAL '30 days'
  2. 对每个 thread_id：DELETE FROM checkpoints WHERE id = $1
- [ ] 9.3 调度：每日凌晨 2:30
- [ ] 9.4 metric `cronjob_a2a_sessions_cleared_total`

## 10. 批量大小与单事务限制

- [ ] 10.1 所有任务每批 1000 行
- [ ] 10.2 每批一个事务，避免单事务过大导致 vacuum 压力
- [ ] 10.3 任务跑完所有批次后退出（不预定时长）

## 11. 配置

- [ ] 11.1 `cronjobs:`
```yaml
cronjobs:
  worker_heartbeat_timeout_seconds: 30
  agent_purge_after_days: 30
  team_purge_after_days: 30
  memory_max_per_user_agent: 100
  memory_age_days: 90
  memory_min_confidence: 0.7
  memory_vector_dedup_threshold: 0.95
  share_link_purge_after_days: 7  # 过期后再保留 N 天
  a2a_session_gc_after_days: 30
  batch_size: 1000
```

## 12. K8s CronJob YAML 占位

- [ ] 12.1 `deploy/k8s/cronjobs/`（仅占位，完整 Helm chart 在 add-monitoring-and-helm）：
```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: agentmesh-worker-heartbeat
spec:
  schedule: "* * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          containers:
          - name: cronjobs
            image: agentmesh/cronjobs:latest
            args: ["-task", "worker_heartbeat_timeout"]
```
- [ ] 12.2 类似为其他 6 个任务

## 13. 指标

- [ ] 13.1 每任务：
  - `cronjob_runs_total{task, status}` (Counter)，status ∈ success/error/skipped(advisory lock 拿不到)
  - `cronjob_duration_seconds{task}` (Histogram)
  - 业务计数（如 cronjob_runs_reset_total / cronjob_agents_purged_total）
- [ ] 13.2 通过 Pushgateway 推送（K8s CronJob 短任务，Prometheus 抓取窗口可能错过）：
  - 任务结束前 push 一次
  - 或保留 5 分钟 sidecar 让 Prometheus 抓取
  - v0.1 用 Pushgateway

## 14. 错误处理

- [ ] 14.1 任务失败 → exit 1，K8s CronJob 视为失败
- [ ] 14.2 单批失败 → 重试 3 次（指数退避 1s/5s/15s）
- [ ] 14.3 全部失败 → 全任务 fail
- [ ] 14.4 部分批次成功部分失败 → 整体 fail（让告警可见）

## 15. 测试

- [ ] 15.1 `worker_heartbeat_test.go`：mock running run 心跳超时 → 验证重置
- [ ] 15.2 `agent_purge_test.go`：mock 30 天前软删 Agent → 验证级联删除完整
- [ ] 15.3 `memory_retention_test.go`：mock 200 条 fact → 100 上限 → 删除 100
- [ ] 15.4 `vector_dedup_test.go`：mock 相似 fact 对 → 验证保留 confidence 高的

## 16. 集成测试

- [ ] 16.1 testcontainers PG：模拟完整数据状态 → 跑各 cronjob → 验证清理结果

## 17. 文档

- [ ] 17.1 docs/operations.md：cronjob 列表 + 调度时间 + 监控告警阈值
- [ ] 17.2 docs/runbook/cronjob-troubleshooting.md：任务失败排查指南
