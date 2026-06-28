# Change: Agent 相关 Schema

## Why

Agent 是核心实体，依赖身份/团队表已就绪。本 proposal 创建 Agent 主表 + 凭证表 + 能力关联表 + 配额表 + 渠道占位表 + 记忆表（含 pgvector）。补上 agent_members 的延后 FK。

## What Changes

- 新建 9 张表：
  - `agents` — Agent 主体（D8 §8.3.1）
  - `agent_api_tokens` — Bearer Token + AK/SK 凭证（§8.3.2）
  - `skills_registry` — 全局 Skill Hub（§8.3.10）
  - `mcp_servers` — 全局 MCP Hub（§8.3.11）
  - `agent_skills` — Agent ↔ Skill 多对多（§8.3.4）
  - `agent_mcp_servers` — Agent ↔ MCP 多对多（§8.3.3）
  - `agent_memories` — 记忆表，含 pgvector embedding（§8.3.5）
  - `agent_quotas` — 配额配置（D17）
  - `agent_channels` — IM 渠道占位（§8.3.6，v0.2 用）
- ALTER `agent_members` 补 FK 到 `agents.agent_id`
- 迁移文件：`0004_agents.up.sql` + `.down.sql`
- pgvector 维度固定 1536（OpenAI text-embedding-3-small）

## Impact

- 影响 spec：`database-schema` MODIFIED（增加新表，不删旧表）
- 影响代码：迁移文件 + 集成测试
- 影响后续 proposal：所有依赖 Agent 的业务都能在此之后写

## Dependencies

- `add-schema-identity-org`（teams/users 必须存在）

## Non-goals

- 不创建 runs 表（下个 proposal）
- 不创建评估表（下个 proposal）
- 不实现 Agent CRUD（业务 proposal）
