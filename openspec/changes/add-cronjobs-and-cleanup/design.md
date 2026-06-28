# Design Decisions

## 单独 cronjobs 二进制 vs Worker 内 goroutine

| 方案 | 取舍 |
|------|------|
| Worker 内 goroutine 跑定时任务 | 简单，但 Worker 死后任务跟着死 |
| 独立 cronjobs 二进制 + K8s CronJob | 一次性运行，调度由 K8s 负责 |
| 单 Cron 服务长进程（kron / robfig/cron） | 需要自己管 scheduler 状态 |

**采纳**：独立 cronjobs 二进制 + K8s CronJob。

理由：

- K8s 已是事实标准调度器
- 任务幂等可重入，多副本风险通过 Advisory Lock 控制
- 任务失败可见（K8s Event）

## Leader election：Advisory Lock vs etcd lease

| 方案 | 取舍 |
|------|------|
| PG Advisory Lock | 已有 PG，无新依赖 |
| etcd lease | 需 etcd（K8s 自带但要暴露） |
| Redis SETNX | 已有 Redis，但分布式锁 corner case 多 |

**采纳**：PG Advisory Lock。

- `pg_try_advisory_lock(lock_id)` 非阻塞，立即返回 true/false
- 会话结束自动释放
- 同一 lock_id 全集群一时刻最多一个 holder

每任务一个固定 lock_id（int64）：

```go
const (
    LockWorkerHeartbeat int64 = 1001
    LockAgentPurge      int64 = 1002
    LockTeamPurge       int64 = 1003
    LockMemoryRetention int64 = 1004
    LockMemoryDedup     int64 = 1005
    LockShareCleanup    int64 = 1006
    LockA2ASessionGC    int64 = 1007
)
```

## K8s CronJob 多副本场景

K8s CronJob 默认 concurrencyPolicy=Allow（允许并发）。我们配置 Forbid：

```yaml
spec:
  concurrencyPolicy: Forbid
```

避免长任务（如 agent_purge）跑慢时下一次实例并发启动。

加上 Advisory Lock 双重保护：即使误配 Allow，并发实例也只有一个能拿到锁。

## 任务调度时间

| 任务 | 调度 |
|------|------|
| worker_heartbeat_timeout | 每分钟 |
| eval_share_cleanup | 02:00 |
| a2a_session_gc | 02:30 |
| memory_retention | 03:00 |
| memory_vector_dedup | 03:30 |
| agent_purge | 04:00 |
| team_purge | 04:15 |

凌晨 2-4 点低峰错峰。team_purge 在 agent_purge 之后（依赖前者清完 agents 行）。

## 批量大小 1000

每批 1000 行：

- 单事务 1000 DELETE 在 PG 5-10ms
- 不持有锁过久（VACUUM 影响小）
- 任务总耗时按数据量分摊（10 万行 = 100 批 = 几秒）

## 任务幂等

每个任务的核心 SQL 用 `WHERE`-条件：

- `deleted_at < NOW() - INTERVAL '30 days'`：第二次跑同样匹配（除非已删）
- `last_heartbeat_time < NOW() - INTERVAL '30s'`：同上
- 第二次跑 0 行匹配 → 无副作用

不需要"状态机"或"已处理标记"。

## agent_purge 级联顺序

PG 外键已 CASCADE：

| 子表 | CASCADE? |
|------|---------|
| agent_members | ON DELETE CASCADE |
| agent_skills | ON DELETE CASCADE |
| agent_mcp_servers | ON DELETE CASCADE |
| agent_api_tokens | ON DELETE CASCADE |
| agent_quotas | ON DELETE CASCADE |

但 `runs` / `run_events` / `agent_memories` 通常不 CASCADE（避免误删）：

- 手工 DELETE 顺序：先 run_events → 后 runs → 后 agent_memories → 后 agents
- 单事务保证一致性

## team_purge 依赖 agent_purge

`teams` 表外键到 `agents.team_id`（如果 agents 还在则 teams 不能删）。`agent_purge` 先跑保证 30 天前软删的 Agent 都被物理清。

如果某 Team 软删但其下还有未软删的 Agent → team_purge 跳过该 Team（spec 已定义"Team 删除前要求 Agent 清理"，但保险起见 cronjob 也校验）。

## memory 向量去重性能

`agent_memories` 用户级 fact 数量 < 100（cron retention 已限制）。两两比较：

- 100 × 100 = 10000 次 cosine
- 单次 ~10μs（pgvector 内置 SIMD）
- 单用户 < 100ms
- 假设 10 万活跃 (uid, agent_id) → 总 10000s = 2.8 小时

接受（每日凌晨低峰跑）。未来优化：

- 仅扫描最近 7 天有新增 fact 的 (uid, agent_id)
- 或用 HNSW 索引做近似最近邻 + 阈值

## A2A session GC

`runs.metadata_json->>'a2a_task' = 'true'` 用 JSONB 索引（pgvector + GIN 已建）。

session GC 不删 runs 表，仅清 checkpoints：

- runs 保留作为审计
- checkpoints 占空间大（eino 状态可能 KB-MB）

复用 30 天阈值（同 agent_purge 一致）。

## Pushgateway vs Prometheus 直接抓

K8s CronJob 是短任务（数秒-数分钟），Prometheus 默认抓取间隔 15s，可能错过。两种方案：

| 方案 | 取舍 |
|------|------|
| Pushgateway | 任务主动 push，简单 |
| Sidecar 长 expose | 任务退出延迟 5 分钟 |

**采纳**：Pushgateway。

- 任务跑完前 push 指标
- Prometheus 从 Pushgateway 拉
- 缺点：Pushgateway 是单点（K8s Deployment 多副本 + Service 解决）

## 错误处理与告警

任务失败 exit 1：

- K8s CronJob status.lastFailedTime 记录
- Kubernetes Event 可被 Loki 采集
- Prometheus 通过 kube-state-metrics 暴露 `kube_cronjob_status_last_schedule_time` / `kube_job_failed`
- 告警规则：「CronJob X 连续 2 次失败」→ P2

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| robfig/cron | K8s CronJob 已经是 scheduler |
| etcd 客户端 | Advisory Lock 已够 |
| temporal.io | 杀鸡用牛刀 |
| Airflow | 同上 |
