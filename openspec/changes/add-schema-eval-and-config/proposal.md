# Change: 评估表与渠道占位 Schema

## Why

完成 Phase 2 Schema 最后一批：评估模块 6 张表（templates / scenarios / runs / run_results / step_results / share_links）+ 渠道占位表（platform_channels / channel_routes，v0.2 用，先建结构）。完成后所有业务能开工。

## What Changes

- 新建 8 张表
- 迁移 `0006_eval_and_channels.up.sql` + `.down.sql`
- 严格按 R3 §3.2.3 评估表 + D8 §8.3.7 渠道表
- v0.1 评估完整支持，渠道仅占位

## Impact

- 影响 spec：`database-schema` ADDED Requirements
- 影响代码：迁移 + 测试 + 预置评估模板 seed

## Dependencies

- `add-schema-agents`（eval_scenarios.agent_id FK）

## Non-goals

- 不实现评估业务逻辑（eval-system proposal）
- 不实现渠道业务（v0.2）
