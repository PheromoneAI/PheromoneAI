# Design Decisions

## 评估表的两阶段命名

- `eval_*`（不含 `agent` 前缀）：评估是独立子系统，全局命名空间
- 与 `agents` 表通过 `eval_scenarios.agent_id` 关联

## test_cases / steps / assertions 用 JSONB 而非独立表

R3 §3.2.1 设计决策：用 JSONB 内嵌在 `eval_scenarios.steps_json` 和 `var_sets`，而非独立表。理由：
- 用户编辑场景是"整体替换"语义
- 测试用例 / 步骤的查询路径只有"按场景拉全部"
- 减少 4 张表（测试用例 / 步骤 / 断言 / 变量集）的运维负担

## 预置模板使用 JSONB

`eval_templates.scenario_json` 是完整场景 JSON 定义，种子值参考 R3 §3.9 各模板示例。Seed 通过 SQL INSERT 写入（v0.1 模板数少，直接写在迁移文件即可）。

## 渠道占位策略

`platform_channels` 和 `channel_routes` 在 v0.1 完全不读不写，但建表为 v0.2 留迁移成本。

`platform_channels.credential_json` 中的凭证（如 FeiShu app_secret）需要 AES-256-GCM 加密存储，但 v0.1 不强制（v0.2 实现 IM 渠道时再补加密层）。

## eval_share_links 主键设计

`share_token` 直接做 PK 而不是 `id BIGSERIAL`：
- token 本身是 URL-safe 随机串，唯一性靠生成保证
- 省一个索引
- 查询永远按 token 查（无其他维度）

## 评估迁移序号

- `0006_eval_and_channels` — 主体
- `0007_seed_eval_templates` — 种子数据

至此 Phase 2 schema 完成，下个 proposal（认证模块）从 `0008` 开始。

## v0.1 评估范围

R3 全量支持，仅 IM 渠道相关延后。本 schema 完整：
- 评估模板 / 场景 / 运行 / 结果 / 分享：6 表全建
- 渠道占位：2 表预建（v0.2 用）
