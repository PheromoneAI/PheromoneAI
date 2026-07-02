# Design Decisions

## runs.assistant_id 不加 FK

`runs.assistant_id` 引用 `agents.agent_id`，但不加 FK：
- Agent 软删除时不希望 CASCADE 删 runs 历史（运营要保留审计）
- Agent 物理删除（30 天保留期后）由 CronJob 单独清理 runs（详见 cronjobs proposal）
- 应用层校验：插入 runs 前查 agents 存在

类似 `runs.caller_agent_id`、`run_events.run_id` 等也不加 FK。

## metadata_json 的标记字段

`runs.metadata_json` 是约定字段，业务约定的 key：
- `eval: true` — 评估 run
- `sandbox: true` — 沙盒 run
- `interrupted_by: "approval"` — HITL 中断
- `tool_call_id: "..."` — 异步回调对应的 tool call
- `token_preallocated: <int>` — 限流预占值
- `caller_run_id: "..."` — A2A 调用方（已有独立字段，metadata 冗余便于查询）

部分功能性索引基于这些 key 创建（如 `ix_runs_eval`）。

## status 状态机

新增 `interrupted` 状态（D10 取消机制）：
```
pending → running → success
                  → failed
                  → cancelled
                  → timeout
                  → interrupted (HITL 等待 OR 用户取消但保留 checkpoint)
```

CHECK 约束完整覆盖：
```sql
CHECK (status IN ('pending','running','success','failed','cancelled','timeout','interrupted'))
```

## thread_type 取值

D8 §8.4.2 列出：user / a2a_session / channel。补充：
- `eval` — 评估 thread（thread_id 前缀 `eval-`）
- `sandbox` — 沙盒 thread（thread_id 前缀 `sandbox-`）

便于按 type 过滤报表。

## run_events 表的事件流职责

run_events 用于**审计与历史回看**，实时事件流走 Redis Stream。run 完成后 Worker 把 Stream 落盘到 run_events，然后清理 Stream key。

不加 FK 是因为：
- run_events 数据量大，长期保留
- runs 可能因配额或保留策略被清理，但事件审计要留更久
- 完全的"分离生命周期"由业务管理

## company_config 表的种子值

`agent_delete_retention_days = 30`（参考 agent-platform spec），其他对齐 D8 §8.3.13。`default_model` 留 null 因 team_models 表还未创建（model-management proposal 创建后回填）。

## 不创建 checkpoints 表

eino 框架内置 `checkpoints` 表，pheromoneai 自实现的 PG CheckpointStore 在 `Set` 时由 eino 协议层管理表 schema。**不在 pheromoneai 迁移中创建该表**，避免与 eino 内部协议冲突。

具体方案：
- worker-eino proposal 中 CheckpointStore 启动时调 `CREATE TABLE IF NOT EXISTS checkpoints ...`
- 或者 worker-eino proposal 中包含 `0006_checkpoints.up.sql` 显式创建

本 schema proposal 保持范围聚焦，不涉及 eino 内部表。

## 迁移序号

`0005_runs_and_runtime` 紧接 `0004_agents`。下一个评估 schema 占 `0006`。
