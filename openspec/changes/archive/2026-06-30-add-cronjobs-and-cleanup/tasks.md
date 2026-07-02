# Tasks

## 1. cronjobs 主程序

- [x] 1.1 `cmd/cronjobs/main.go`：
  - 加载 config + slog
  - 解析命令行参数 `-task=<name>`（K8s CronJob 单任务执行）
  - 或 `-all` 跑全部任务（开发用）
  - 启动指定任务，完成后 os.Exit(0)
- [x] 1.2 任务清单（注册表）：
  - `worker_heartbeat_timeout`
  - `agent_purge`
  - `team_purge`
  - `memory_retention`
  - `memory_vector_dedup`
  - `eval_share_cleanup`
  - `a2a_session_gc`

## 2. Leader election

- [x] 2.1 `internal/cronjobs/leader.go`：
```go
func WithAdvisoryLock(ctx, db, lockID int64, fn func() error) error
```
- [x] 2.2 实现：
  - PG `SELECT pg_try_advisory_lock($1)`
  - 拿到 true → 跑 fn → 完成后 `pg_advisory_unlock`
  - 拿到 false → return nil（其他副本在跑）
- [x] 2.3 每个任务一个固定 lock_id（如 worker_heartbeat=1001, agent_purge=1002, ...）

## 3. Worker 心跳超时

- [x] 3.1 `internal/cronjobs/worker_heartbeat_timeout.go`：
```go
func Run(ctx, db) error
```
- [x] 3.2 SQL：
```sql
UPDATE runs
SET status = 'pending', worker_id = NULL, last_heartbeat_time = NULL
WHERE status = 'running'
  AND last_heartbeat_time < NOW() - INTERVAL '30 seconds'
RETURNING run_id;
```
- [x] 3.3 调度：每分钟一次（K8s CronJob `* * * * *`）
- [x] 3.4 阈值 `worker.heartbeat_timeout_seconds`（默认 30，可配）
- [x] 3.5 metric `cronjob_runs_reset_total` += 影响行数

## 4. Agent 物理清理

- [x] 4.1 `internal/cronjobs/agent_purge.go`：
- [x] 4.2 流程：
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
- [x] 4.3 调度：每日凌晨 4 点
- [x] 4.4 metric `cronjob_agents_purged_total`
- [x] 4.5 写审计日志：`slog.Warn("agent_purged", agent_id, removed_runs_count, ...)`

## 5. Team 物理清理

- [x] 5.1 `internal/cronjobs/team_purge.go`：
- [x] 5.2 SQL（依赖 team_members CASCADE，agents 应已先被 agent_purge 物理清）：
```sql
DELETE FROM teams
WHERE deleted_at < NOW() - INTERVAL '30 days'
  AND NOT EXISTS (SELECT 1 FROM agents WHERE agents.team_id = teams.team_id)
RETURNING team_id;
```
- [x] 5.3 调度：每日凌晨 4 点（在 agent_purge 之后）
- [x] 5.4 metric `cronjob_teams_purged_total`

## 6. Memory 数量/时效淘汰

- [x] 6.1 `internal/cronjobs/memory_retention.go`：
- [x] 6.2 数量上限淘汰：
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
- [x] 6.3 时效淘汰：
```sql
DELETE FROM agent_memories
WHERE memory_type = 'fact'
  AND confidence < 0.7
  AND (last_accessed_at < NOW() - INTERVAL '90 days' OR last_accessed_at IS NULL AND created_at < NOW() - INTERVAL '90 days')
RETURNING id;
```
- [x] 6.4 显式过期：
```sql
DELETE FROM agent_memories WHERE expires_at < NOW()
```
- [x] 6.5 调度：每日凌晨 3 点
- [x] 6.6 metric `cronjob_memories_pruned_total{reason}` reason ∈ {count, age, explicit}

## 7. Memory 向量去重

- [x] 7.1 `internal/cronjobs/memory_vector_dedup.go`：
- [x] 7.2 流程：
  1. SELECT DISTINCT uid, agent_id FROM agent_memories WHERE memory_type='fact'
  2. 对每对 (uid, agent_id)：
     - SELECT * FROM agent_memories WHERE uid=$1 AND agent_id=$2 AND memory_type='fact'
     - 两两计算 cosine similarity（embedding <=> 操作符）
     - similarity > 0.95 → 保留 confidence 高，DELETE 低
- [x] 7.3 调度：每日凌晨 3:30
- [x] 7.4 metric `cronjob_memory_dedup_removed_total`
- [x] 7.5 性能：每 (uid, agent_id) 平均 < 100 条 fact，两两比较 O(n²) 可接受；< 10ms / 用户

## 8. Eval 分享链接清理

- [x] 8.1 `internal/cronjobs/eval_share_cleanup.go`：
- [x] 8.2 SQL：
```sql
DELETE FROM eval_share_links
WHERE expires_at < NOW() - INTERVAL '7 days'
RETURNING token;
```
- [x] 8.3 调度：每日凌晨 2 点
- [x] 8.4 metric `cronjob_share_links_purged_total`

## 9. A2A session GC

- [x] 9.1 `internal/cronjobs/a2a_session_gc.go`：
- [x] 9.2 流程：
  1. SELECT DISTINCT thread_id FROM runs WHERE metadata_json->>'a2a_task'='true' AND thread_id LIKE 'a2a-session-%' AND updated_at < NOW() - INTERVAL '30 days'
  2. 对每个 thread_id：DELETE FROM checkpoints WHERE id = $1
- [x] 9.3 调度：每日凌晨 2:30
- [x] 9.4 metric `cronjob_a2a_sessions_cleared_total`

## 10. 批量大小与单事务限制

- [x] 10.1 所有任务每批 1000 行
- [x] 10.2 每批一个事务，避免单事务过大导致 vacuum 压力
- [x] 10.3 任务跑完所有批次后退出（不预定时长）

## 11. 配置

- [x] 11.1 `cronjobs:`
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

- [x] 12.1 `deploy/k8s/cronjobs/`（仅占位，完整 Helm chart 在 add-monitoring-and-helm）：
```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: pheromoneai-worker-heartbeat
spec:
  schedule: "* * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          containers:
          - name: cronjobs
            image: pheromoneai/cronjobs:latest
            args: ["-task", "worker_heartbeat_timeout"]
```
- [x] 12.2 类似为其他 6 个任务

## 13. 指标

- [x] 13.1 每任务：
  - `cronjob_runs_total{task, status}` (Counter)，status ∈ success/error/skipped(advisory lock 拿不到)
  - `cronjob_duration_seconds{task}` (Histogram)
  - 业务计数（如 cronjob_runs_reset_total / cronjob_agents_purged_total）
- [x] 13.2 通过 Pushgateway 推送（K8s CronJob 短任务，Prometheus 抓取窗口可能错过）：
  - 任务结束前 push 一次
  - 或保留 5 分钟 sidecar 让 Prometheus 抓取
  - v0.1 用 Pushgateway

## 14. 错误处理

- [x] 14.1 任务失败 → exit 1，K8s CronJob 视为失败
- [x] 14.2 单批失败 → 重试 3 次（指数退避 1s/5s/15s）
- [x] 14.3 全部失败 → 全任务 fail
- [x] 14.4 部分批次成功部分失败 → 整体 fail（让告警可见）

## 15. 测试

- [x] 15.1 `worker_heartbeat_test.go`：mock running run 心跳超时 → 验证重置
- [x] 15.2 `agent_purge_test.go`：mock 30 天前软删 Agent → 验证级联删除完整
- [x] 15.3 `memory_retention_test.go`：mock 200 条 fact → 100 上限 → 删除 100
- [x] 15.4 `vector_dedup_test.go`：mock 相似 fact 对 → 验证保留 confidence 高的

## 16. 集成测试

- [x] 16.1 testcontainers PG：模拟完整数据状态 → 跑各 cronjob → 验证清理结果

## 17. 文档

- [x] 17.1 docs/operations.md：cronjob 列表 + 调度时间 + 监控告警阈值
- [x] 17.2 docs/runbook/cronjob-troubleshooting.md：任务失败排查指南

## 18. 落地偏差（以现有 schema/代码为准）

1. **`eval_share_links` 主键列名是 `share_token` 非 `token`**（migrations/0006 line 193）。spec delta 各 SQL 的 `RETURNING token` 实现为 `RETURNING share_token`。
2. **`a2a_session_gc` 的 `metadata_json->>'a2a_task'='true'` 是凭空 key**。a2a 落地（CreateA2ARun）从不写该 key；a2a run 的真实标记是 `runs.source='a2a'`（硬编码）+ `a2a_session_id IS NOT NULL`（== thread_id，带 `a2a-session-` 前缀，SessionIDPrefix）。候选扫描改为 `source='a2a' AND a2a_session_id IS NOT NULL AND thread_id LIKE 'a2a-session-%' AND updated_at < NOW() - INTERVAL '30 days'`，`ix_runs_a2a_session` 部分索引加速。
3. **`agent_purge` 的 `DELETE FROM runs WHERE agent_id=$1` 列名笔误** → 实际列是 `assistant_id`（migrations/0005，runs 无 FK to agents by design）。级联删除顺序：run_events（按 run membership）→ runs → agent_memories → agents（CASCADE 清 tokens/skills/mcp/members/quotas）。
4. **proposal「修改 internal/config/schema.go」是笔误** → config 结构在 `internal/config/config.go` + defaults 在 `internal/config/loader.go`。`ComponentCronjobs` 枚举 + `validateComponent` 的 `ComponentCronjobs` 分支已存在（bootstrap 阶段建），本 change 加 `CronjobsConfig` struct + `setDefaults` + `envBoundKeys` + `validateCronjobs`。
5. **cronjobs 不挂 /metrics 端点**（短任务跑完退出，端点无意义）。tasks 10.2「修改 cmd/cronjobs/main.go 注册 /metrics」是笔误，不实现。仅 push 指标到 Pushgateway（`client_golang/prometheus/push` 子包已在 go.mod，无需 go get）。
6. **Pushgateway push 失败 → WARN 不影响 exit code**（监控软依赖，非业务失败）。
7. **`memory_retention` 数量上限淘汰拆两步**：sqlc 无法解析 `ROW_NUMBER` 别名 `rn` 在 DELETE/SELECT 谓词中（CTE/子查询/UUSING 都报 `column "rn" does not exist`），改为 `PruneFactsByCount` 手写 CTE `SELECT id` + `DeleteMemoriesByIDs` 批量删（`ANY(int8[])`）。
8. **`agent_purge` 级联删除封装为 `PurgeAgent(ctx, agentID)` 事务方法**（store 层 `pool.BeginTx` 包 9 步 DELETE），非任务层逐表调。`DeleteRunsByAssistant`/`DeleteMemoriesByAssistant` 用 `:execrows` 返回行数供审计日志。
9. **Advisory Lock 用 `pgxpool.Acquire` 拿专属连接**绑定会话锁（pg_try_advisory_lock 是会话级，lock/unlock 必须同连接）。`Locker` 接口抽象（`pgLocker` 生产 + `fakeLocker` 单测）。
10. **`Ids` → `IDs`**（revive var-naming）：sqlc query 名 `DeleteMemoriesByIDs`，接口/store/fake 全用 `IDs`。
11. **gosec G115**：config int→int32 转换用 `clampInt32` helper（同 worker/eval 惯例，config 已 validate 范围，clamp 是 no-op）。
12. **集成测试 seed SQL 拆单语句**：pgx extended protocol 拒绝带参数（`$1`）的多语句 Exec（42601），`seedUserTeamAgent` 拆 3 个独立 Exec；纯字面量多语句可走 simple protocol。

无 migration（复用 0002/0004/0005/0006/0010/0013 已建表）。
