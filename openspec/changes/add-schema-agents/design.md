# Design Decisions

## pgvector 维度选择

固定 `VECTOR(1536)`：
- OpenAI `text-embedding-3-small` 维度 1536
- 也兼容 OpenAI ada-002 / gpt-4 系列
- 阿里通义 1024 维或 BGE-M3 1024 维需要 cast 或截取，留待 v0.2 处理多 provider

## HNSW 索引创建时机

不在本迁移创建 HNSW 索引：
- 数据量 < 10K 时暴力扫描更快
- HNSW 索引创建慢（数据量大时 O(N log N)）
- 监控建议：`SELECT COUNT(*) FROM agent_memories WHERE memory_type='fact'` 达到 10K 时手动创建：
```sql
CREATE INDEX CONCURRENTLY ix_am_embedding ON agent_memories
USING hnsw (embedding vector_cosine_ops)
WHERE memory_type = 'fact';
```
- 用 CONCURRENTLY 避免锁表

## 部分唯一索引：team 内 name 唯一

```sql
CREATE UNIQUE INDEX ix_agents_team_name
ON agents (team_id, name)
WHERE deleted_at IS NULL;
```

软删除场景下，name 解放可复用，避免删除后无法用同名创建。

## model_name 字段不加 FK

`agents.model_name` 引用 `team_models.id`，但 team_models 表由 model-management proposal 创建（不在本批 schema）。本迁移不加 FK，由后续 ALTER 补上。

理由与 agent_members.agent_id 一致：保持 schema proposal 内聚。

## status / visibility 用 CHECK

每个 enum 字段都加 CHECK 约束，PostgreSQL 报错信息清晰，迁移简单。

## agent_channels 占位

v0.1 defer IM 渠道，但表先建好：
- 减少 v0.2 迁移成本
- 允许 v0.1 测试时手工插入 row 调试
- 不会增加 v0.1 业务复杂度（应用层不读不写）

## agent_memories 唯一约束

`UNIQUE (uid, agent_id, memory_type, content_md5)`：
- context 类型用 `content_md5='context'` 固定值，所以 6 个 context 子类型各自一行
- fact 类型用 md5(content) 真实哈希，相同内容触发 UPSERT

## agent_quotas PK = agent_id

每个 Agent 最多一行配额配置，PK 即外键：
- 简化业务（不需要按 quota_id 索引）
- 软删除 Agent 时级联清理

## 配额 window 限制

`total_tokens_window CHECK in ('day','week','month')`：
- 不支持任意时间窗口，简化 Redis key 命名
- 业务上够用（按月、周、日是常见周期）

## 迁移序号

`0004_agents` 紧接 `0003_seed_platform_admin`。下一个 proposal 占 `0005_runs_and_runtime`。

## 测试覆盖关键点

- pgvector 插入 + cosine 查询正常
- 各 CHECK 约束生效（status/visibility/role 等）
- 多对多 CASCADE 删除（删 agents → agent_skills 行也消失）
- agent_members FK 补齐后约束生效
