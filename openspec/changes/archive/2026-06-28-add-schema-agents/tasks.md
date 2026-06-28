# Tasks

## 1. agents 表

- [x] 1.1 创建 `migrations/0004_agents.up.sql` 含 `agents` 表 DDL（D8 §8.3.1 字段全集）：
  - 主键 / 名称 / SOUL / avatar
  - `model_name`（指向 team_models.id，待 model_management proposal 加 FK）
  - `tool_groups` / `thinking_enabled` / `reasoning_effort`
  - `status` (CHECK in `draft|published|disabled|archived`)
  - `team_id` FK REFERENCES teams(team_id)
  - `visibility` (CHECK in `private|public`)
  - `subagent_enabled` / `max_concurrent_subagents`
  - `agent_card` JSONB（A2A 用）
  - `extra_config` JSONB
  - `created_by` / `created_at` / `updated_at` / `deleted_at`
- [x] 1.2 索引：`ix_agents_team`, `ix_agents_status` (partial WHERE published), `ix_agents_visibility` (partial)
- [x] 1.3 UNIQUE 约束：`(team_id, name) WHERE deleted_at IS NULL`（部分唯一）

## 2. agent_api_tokens 表

- [x] 2.1 `agent_api_tokens`：id PK, agent_id FK CASCADE, token_type CHECK in (bearer, aksk), token_name, token_prefix, token_hash, scopes JSONB, access_key, secret_key_encrypted, created/last_used/expires/revoked_at
- [x] 2.2 索引：`ix_tokens_agent`, `ix_tokens_hash (partial WHERE bearer)`

## 3. skills_registry / mcp_servers 表

- [x] 3.1 `skills_registry`：skill_id PK, name UNIQUE, description, version, skill_source (builtin/custom/organization), storage_url, storage_size, storage_sha256, license, compatibility, allowed_tools JSONB, enabled, created_by, timestamps
- [x] 3.2 索引：`ix_skills_enabled (partial WHERE enabled)`
- [x] 3.3 `mcp_servers`：mcp_server_id PK, name UNIQUE, description, transport_type CHECK in (stdio/sse/streamable_http), command, args JSONB, env JSONB, server_url, headers JSONB, oauth_config JSONB, callback_enabled, callback_param_name, tool_search_enabled, enabled, timestamps
- [x] 3.4 索引：`ix_mcp_enabled (partial WHERE enabled)`

## 4. agent_skills / agent_mcp_servers 多对多

- [x] 4.1 `agent_skills`：agent_id FK CASCADE, skill_id FK CASCADE, load_strategy CHECK in (on_demand, preload), created_at, PK(agent_id, skill_id)
- [x] 4.2 `agent_mcp_servers`：agent_id FK CASCADE, mcp_server_id FK CASCADE, override_config JSONB, created_at, PK(agent_id, mcp_server_id)

## 5. agent_memories 表（含 pgvector）

- [x] 5.1 `CREATE EXTENSION IF NOT EXISTS vector;` 已由 0001 init 完成
- [x] 5.2 创建 `agent_memories`：id BIGSERIAL PK, uid, agent_id FK CASCADE, memory_type CHECK 覆盖 7 种取值, fact_category CHECK in (preference/knowledge/context/behavior/goal/NULL), content, content_md5, confidence, embedding VECTOR(1536), source_thread_id, access_count, last_accessed_at, timestamps, expires_at, UNIQUE(uid, agent_id, memory_type, content_md5)
- [x] 5.3 索引：
  - `ix_am_context (uid, agent_id, memory_type) WHERE memory_type != 'fact'`
  - HNSW 向量索引暂不创建（数据量 < 10K 暴力扫描更快），由 monitoring proposal 在数据量达到阈值时手动添加

## 6. agent_quotas 表

- [x] 6.1 `agent_quotas`：agent_id PK FK CASCADE, total_tokens_limit, total_tokens_window CHECK in (day/week/month), per_user_daily_limit, per_user_hourly_limit, rpm_limit, soft_limit, enabled, updated_by, created_at, updated_at

## 7. agent_channels 表（v0.2 占位）

- [x] 7.1 `agent_channels`：id BIGSERIAL PK, agent_id FK CASCADE, channel_type, enabled, credential_json JSONB, route_config JSONB, timestamps, UNIQUE(agent_id, channel_type)
- [x] 7.2 索引：`ix_channels_agent`
- [x] 7.3 标记表注释：「v0.2 IM 渠道用，v0.1 不写入」

## 8. agent_members FK 补齐

- [x] 8.1 `ALTER TABLE agent_members ADD CONSTRAINT fk_agent FOREIGN KEY (agent_id) REFERENCES agents(agent_id) ON DELETE CASCADE`

## 9. down.sql

- [x] 9.1 反向 DROP 顺序：
  - 9.1.a ALTER agent_members DROP CONSTRAINT fk_agent
  - 9.1.b DROP TABLE: agent_channels, agent_quotas, agent_memories, agent_mcp_servers, agent_skills, mcp_servers, skills_registry, agent_api_tokens, agents

## 10. 测试

- [x] 10.1 `test/migrations/agents_test.go`：up/down 可逆 + 各 CHECK 生效 + CASCADE 行为
- [x] 10.2 测试 pgvector 字段：插入向量 + cosine 查询
- [x] 10.3 测试部分唯一索引：同 team 删除后可再创建同名 agent

## 11. 文档

- [x] 11.1 更新 `docs/operations.md`：标注 agent_channels v0.2 用、agent_memories HNSW 索引创建时机
