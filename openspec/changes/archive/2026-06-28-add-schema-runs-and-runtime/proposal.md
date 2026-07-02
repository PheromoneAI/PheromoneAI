# Change: Runtime 表 Schema（runs / threads / events 等）

## Why

执行引擎和事件溯源都依赖 runtime 表族。本 proposal 创建 runs、threads_meta、run_events、feedback、run_approvals、thread_data 六张运行时核心表，所有字段对齐 D8 §8.4 完整 DDL（不是 hermes-agent 增量 ALTER 版本）。

## What Changes

- 新建 6 张运行时表
- 迁移 `0005_runs_and_runtime.up.sql` + `.down.sql`
- 严格按 D8 §8.4.1 - §8.4.4 完整字段（含 A2A 扩展、Token 计量字段）
- 不依赖 hermes-agent 的"增量 ALTER"路径（pheromoneai 是新建项目）

## Impact

- 影响 spec：`database-schema` ADDED Requirements
- 影响代码：迁移文件 + 测试

## Dependencies

- `add-schema-agents`（runs.assistant_id 引用 agents.agent_id）

## Non-goals

- 不创建 evaluation 表（下个 proposal）
- 不创建 checkpoints 表（eino 框架自管理，启动时由 eino 自动迁移）
