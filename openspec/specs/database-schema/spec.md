# database-schema Specification

## Purpose
TBD - created by archiving change add-schema-identity-org. Update Purpose after archive.
## Requirements
### Requirement: users 表

系统 SHALL 创建 `users` 表存储 B 端平台用户主身份，字段与 `docs/design/08-database-schema.md § 8.3.-1` 一致。

#### Scenario: 表结构

- **WHEN** 迁移 `0002_identity_and_org.up.sql` 执行
- **THEN** SHALL 创建 `users` 表，字段：
  - `user_id VARCHAR(64) PRIMARY KEY`
  - `display_name VARCHAR(128)`
  - `avatar_url VARCHAR(512)`
  - `is_platform_admin BOOLEAN DEFAULT FALSE NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `last_login_at TIMESTAMPTZ`

### Requirement: user_identities 表

系统 SHALL 创建 `user_identities` 表支持多登录方式绑定到同一 user_id，含 `UNIQUE(provider, subject)` 约束防止跨用户重复绑定。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `user_identities`，字段：
  - `id SERIAL PRIMARY KEY`
  - `user_id VARCHAR(64) NOT NULL REFERENCES users(user_id) ON DELETE CASCADE`
  - `provider VARCHAR(32) NOT NULL`
  - `subject VARCHAR(256) NOT NULL`
  - `display_name VARCHAR(128)`
  - `linked_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
- **AND** 含约束 `UNIQUE (provider, subject)`
- **AND** 含索引 `ix_user_identities_user (user_id)`

#### Scenario: 唯一约束生效

- **WHEN** 尝试 INSERT 两条 (provider='github', subject='12345', user_id 不同)
- **THEN** 第二条失败，返回 PG 错误码 `23505` (unique_violation)

#### Scenario: 级联删除

- **WHEN** 删除 users 中的一行
- **THEN** 关联的 user_identities 行 SHALL 自动级联删除

### Requirement: user_mappings 表

系统 SHALL 创建 `user_mappings` 表用于 C 端终端用户跨渠道身份统一，与 B 端 user_identities 完全隔离。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `user_mappings`，字段：
  - `id SERIAL PRIMARY KEY`
  - `uid VARCHAR(64) NOT NULL`
  - `source VARCHAR(32) NOT NULL`
  - `source_user_id VARCHAR(256) NOT NULL`
  - `display_name VARCHAR(128)`
  - `linked_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `linked_by VARCHAR(64)`
  - `metadata JSONB DEFAULT '{}'::jsonb NOT NULL`
- **AND** 含约束 `UNIQUE (source, source_user_id)` 和 `UNIQUE (uid, source)`
- **AND** 含索引 `ix_user_mappings_uid (uid)`

### Requirement: teams 表

系统 SHALL 创建 `teams` 表作为组织容器，含软删除字段。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `teams`，字段：
  - `team_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `avatar VARCHAR(512)`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `deleted_at TIMESTAMPTZ`

#### Scenario: created_by 不加外键

- **GIVEN** teams 表定义
- **THEN** SHALL NOT 对 `created_by` 字段添加外键到 `users`
- **AND** 仅作为审计字段，允许 dangling（用户被删后仍保留）

### Requirement: team_members 表

系统 SHALL 创建 `team_members` 表管理用户与 Team 的归属，复合主键 `(team_id, user_id)`，role 字段用 CHECK 约束。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `team_members`，字段：
  - `team_id VARCHAR(64) NOT NULL REFERENCES teams(team_id) ON DELETE CASCADE`
  - `user_id VARCHAR(64) NOT NULL REFERENCES users(user_id)`
  - `role VARCHAR(16) NOT NULL DEFAULT 'member'`
  - `joined_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
- **AND** PRIMARY KEY `(team_id, user_id)`
- **AND** 索引 `ix_team_members_user (user_id)`
- **AND** CHECK 约束 `role IN ('owner','admin','member')`

#### Scenario: 非法 role 拒绝

- **WHEN** INSERT `(team_id, user_id, role='invalid')`
- **THEN** PG 返回 `23514` (check_violation)

### Requirement: agent_members 表

系统 SHALL 创建 `agent_members` 表用于 Agent 级 RBAC，结构与 team_members 类似但 role 取值不同。`agent_id` 外键 在本迁移**不**创建，由后续 schema-agents proposal 补上。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_members`，字段：
  - `agent_id VARCHAR(64) NOT NULL`（暂无 FK）
  - `user_id VARCHAR(64) NOT NULL REFERENCES users(user_id)`
  - `role VARCHAR(16) NOT NULL DEFAULT 'read'`
  - `added_by VARCHAR(64)`
  - `added_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
- **AND** PRIMARY KEY `(agent_id, user_id)`
- **AND** 索引 `ix_agent_members_user (user_id)`
- **AND** CHECK 约束 `role IN ('admin','write','read')`

#### Scenario: FK 延迟添加

- **GIVEN** 本迁移完成后 agent_members 存在但 agent_id 无 FK
- **THEN** 业务代码 SHALL NOT 写入 agent_members 直到 schema-agents proposal 创建 agents 表
- **AND** 后续 proposal `add-schema-agents` 通过 `ALTER TABLE agent_members ADD CONSTRAINT fk_agent FOREIGN KEY (agent_id) REFERENCES agents(agent_id) ON DELETE CASCADE` 补 FK

### Requirement: 平台管理员预置

系统 SHALL 通过种子迁移 `0003_seed_platform_admin.up.sql` 预置一条 `users` 记录，`is_platform_admin=TRUE`，等待首次 OIDC 登录绑定身份。

#### Scenario: 种子数据

- **WHEN** 迁移 `0003_seed_platform_admin.up.sql` 执行
- **THEN** `users` 表存在一条记录：
  - `user_id = 'u_admin'`
  - `is_platform_admin = TRUE`
  - `display_name = 'Platform Admin'`（占位，登录后由 OIDC 信息更新）
- **AND** `user_identities` 中**无**对应行（等待登录绑定）

### Requirement: 迁移可逆

系统 SHALL 提供对应的 `0002` 和 `0003` `.down.sql` 文件，反向 DROP 表与种子记录，保证 CI migration-test 通过。

#### Scenario: 反向迁移

- **WHEN** 执行 `migrate down 2`
- **THEN** 依序：
  - 删除 `u_admin` 种子记录
  - DROP TABLE agent_members, team_members, teams, user_mappings, user_identities, users
- **AND** 回滚后 DB 仅含 `0001_init` 创建的扩展和空 schema

### Requirement: 集成测试覆盖

系统 SHALL 通过 `test/migrations/identity_test.go` 验证本批迁移的可重放性和约束生效。

#### Scenario: 完整往返

- **WHEN** 集成测试运行
- **THEN** 依序：
  - 起 testcontainers PG
  - `migrate up` 到本迁移
  - 校验所有表和索引存在
  - INSERT 一条 user / team / team_member 走通
  - 测试唯一约束、CHECK 约束、CASCADE 行为
  - `migrate down` 反向回滚
  - 校验表全部删除

### Requirement: agents 表

系统 SHALL 创建 `agents` 主表，结构对齐 `docs/design/08-database-schema.md § 8.3.1`，含 agent_card JSONB 字段以支持 A2A 协议。`team_id` 外键约束生效，`model_name` 字段暂不加外键（待 model-management proposal）。

#### Scenario: 表结构

- **WHEN** 迁移 `0004_agents.up.sql` 执行
- **THEN** SHALL 创建 `agents`，至少包含字段：
  - `agent_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `soul TEXT DEFAULT '' NOT NULL`
  - `avatar VARCHAR(512)`
  - `model_name VARCHAR(128)`（暂无 FK）
  - `tool_groups JSONB`
  - `thinking_enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `reasoning_effort VARCHAR(10) DEFAULT 'medium' NOT NULL`
  - `status VARCHAR(16) DEFAULT 'draft' NOT NULL`
  - `team_id VARCHAR(64) NOT NULL REFERENCES teams(team_id)`
  - `visibility VARCHAR(16) DEFAULT 'private' NOT NULL`
  - `subagent_enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `max_concurrent_subagents INTEGER DEFAULT 3 NOT NULL`
  - `agent_card JSONB`
  - `extra_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at`、`updated_at`、`deleted_at`

#### Scenario: 字段约束

- **WHEN** 检查 agents 表约束
- **THEN** 包含：
  - CHECK `status IN ('draft','published','disabled','archived')`
  - CHECK `visibility IN ('private','public')`
  - CHECK `reasoning_effort IN ('low','medium','high')`
- **AND** 部分唯一索引 `ix_agents_team_name` 在 `(team_id, name) WHERE deleted_at IS NULL` 上

#### Scenario: 状态/可见性索引

- **WHEN** 迁移完成
- **THEN** 存在索引：
  - `ix_agents_team (team_id)`
  - `ix_agents_status (status) WHERE status = 'published'`
  - `ix_agents_visibility (visibility) WHERE status = 'published' AND visibility = 'public'`

### Requirement: agent_api_tokens 表

系统 SHALL 创建 `agent_api_tokens` 表存储 Bearer Token 和 AK/SK 凭证。Token 明文不入库，仅存 SHA-256 hash 和 prefix。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_api_tokens` 含：
  - `id VARCHAR(64) PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `token_type VARCHAR(16) NOT NULL`（CHECK `IN ('bearer','aksk')`）
  - `token_name VARCHAR(128)`
  - `token_prefix VARCHAR(16)`
  - `token_hash VARCHAR(128)`
  - `scopes JSONB DEFAULT '["runs:create","runs:read"]'::jsonb NOT NULL`
  - `access_key VARCHAR(64)`、`secret_key_encrypted VARCHAR(256)`
  - `created_at`、`last_used_at`、`expires_at`、`revoked_at`
- **AND** 索引 `ix_tokens_agent (agent_id)` 和 `ix_tokens_hash (token_hash) WHERE token_type = 'bearer'`

### Requirement: skills_registry 表

系统 SHALL 创建 `skills_registry` 全局 Skill 注册表，记录 SKILL.md 文件元数据（存储 URL + SHA-256）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `skills_registry` 含字段：
  - `skill_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(64) NOT NULL UNIQUE`
  - `description TEXT DEFAULT '' NOT NULL`
  - `version VARCHAR(16) DEFAULT '1.0.0' NOT NULL`
  - `skill_source VARCHAR(16) NOT NULL`（CHECK `IN ('builtin','custom','organization')`）
  - `storage_url VARCHAR(1024) NOT NULL`
  - `storage_size BIGINT`
  - `storage_sha256 VARCHAR(64)`
  - `license VARCHAR(64)`
  - `compatibility VARCHAR(500)`
  - `allowed_tools JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `created_by VARCHAR(64)`、`created_at`、`updated_at`
- **AND** 索引 `ix_skills_enabled (enabled) WHERE enabled = TRUE`

### Requirement: mcp_servers 表

系统 SHALL 创建 `mcp_servers` 全局 MCP 注册表，支持 stdio / sse / streamable_http 三种传输方式。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `mcp_servers` 含字段：
  - `mcp_server_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(128) NOT NULL UNIQUE`
  - `description TEXT DEFAULT '' NOT NULL`
  - `transport_type VARCHAR(16) NOT NULL`（CHECK `IN ('stdio','sse','streamable_http')`）
  - `command VARCHAR(256)`、`args JSONB DEFAULT '[]'::jsonb NOT NULL`、`env JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `server_url VARCHAR(512)`、`headers JSONB DEFAULT '{}'::jsonb NOT NULL`、`oauth_config JSONB`
  - `callback_enabled BOOLEAN DEFAULT FALSE NOT NULL`、`callback_param_name VARCHAR(64)`
  - `tool_search_enabled BOOLEAN DEFAULT FALSE NOT NULL`
  - `enabled BOOLEAN DEFAULT TRUE NOT NULL`、`created_at`、`updated_at`
- **AND** 索引 `ix_mcp_enabled (enabled) WHERE enabled = TRUE`

### Requirement: agent_skills 与 agent_mcp_servers 多对多表

系统 SHALL 创建两张 Agent ↔ 能力关联表，CASCADE 删除保证一致性。

#### Scenario: agent_skills

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_skills`：
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `skill_id VARCHAR(64) NOT NULL REFERENCES skills_registry(skill_id) ON DELETE CASCADE`
  - `load_strategy VARCHAR(16) DEFAULT 'on_demand' NOT NULL`（CHECK `IN ('on_demand','preload')`）
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - PRIMARY KEY `(agent_id, skill_id)`

#### Scenario: agent_mcp_servers

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_mcp_servers`：
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `mcp_server_id VARCHAR(64) NOT NULL REFERENCES mcp_servers(mcp_server_id) ON DELETE CASCADE`
  - `override_config JSONB`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - PRIMARY KEY `(agent_id, mcp_server_id)`

### Requirement: agent_memories 表（含 pgvector）

系统 SHALL 创建 `agent_memories` 表统一存储 context + fact 类型记忆，含 `VECTOR(1536)` 字段供混合检索。HNSW 索引在本迁移**不**创建，由后续运维 proposal 在数据量达 10K 时手动创建。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_memories` 含字段：
  - `id BIGSERIAL PRIMARY KEY`
  - `uid VARCHAR(64) NOT NULL`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `memory_type VARCHAR(32) NOT NULL`（CHECK 覆盖 7 个类型）
  - `fact_category VARCHAR(32)`（CHECK `IN ('preference','knowledge','context','behavior','goal') OR NULL`）
  - `content TEXT NOT NULL`
  - `content_md5 VARCHAR(32) NOT NULL`
  - `confidence FLOAT DEFAULT 1.0 NOT NULL`
  - `embedding VECTOR(1536)`
  - `source_thread_id VARCHAR(64)`
  - `access_count INTEGER DEFAULT 0 NOT NULL`
  - `last_accessed_at TIMESTAMPTZ`
  - `created_at`、`updated_at`、`expires_at`
- **AND** UNIQUE 约束 `(uid, agent_id, memory_type, content_md5)`
- **AND** 部分索引 `ix_am_context (uid, agent_id, memory_type) WHERE memory_type != 'fact'`

#### Scenario: pgvector 插入与查询

- **WHEN** INSERT 一行 fact 含 `embedding = '[...]'::vector`
- **THEN** SHALL 成功插入
- **AND** 可执行 `SELECT * FROM agent_memories ORDER BY embedding <=> $1 LIMIT 10` 拿 cosine 距离 top 10

### Requirement: agent_quotas 表

系统 SHALL 创建 `agent_quotas` 表，主键为 `agent_id`，每 Agent 最多一行配额配置。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_quotas` 含字段：
  - `agent_id VARCHAR(64) PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `total_tokens_limit BIGINT`
  - `total_tokens_window VARCHAR(16) DEFAULT 'month' NOT NULL`（CHECK `IN ('day','week','month')`）
  - `per_user_daily_limit INTEGER`
  - `per_user_hourly_limit INTEGER`
  - `rpm_limit INTEGER`
  - `soft_limit BOOLEAN DEFAULT FALSE NOT NULL`
  - `enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `updated_by VARCHAR(64)`
  - `created_at`、`updated_at`

### Requirement: agent_channels 表（v0.2 占位）

系统 SHALL 创建 `agent_channels` 表作为 v0.2 IM 渠道占位，v0.1 不写入业务数据，但表结构需对齐 D8 §8.3.6。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `agent_channels`：
  - `id BIGSERIAL PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `channel_type VARCHAR(32) NOT NULL`
  - `enabled BOOLEAN DEFAULT FALSE NOT NULL`
  - `credential_json JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `route_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `created_at`、`updated_at`
  - UNIQUE `(agent_id, channel_type)`
- **AND** 索引 `ix_channels_agent (agent_id)`
- **AND** 表注释含 "v0.2 reserved, do not insert in v0.1"

### Requirement: agent_members 外键补齐

系统 SHALL 通过本迁移补齐 `agent_members.agent_id` 到 `agents.agent_id` 的外键约束。

#### Scenario: ALTER 添加约束

- **WHEN** 迁移执行
- **THEN** SHALL 执行 `ALTER TABLE agent_members ADD CONSTRAINT fk_agent_members_agent FOREIGN KEY (agent_id) REFERENCES agents(agent_id) ON DELETE CASCADE`
- **AND** 此后插入未存在 agent_id 的行返回 `23503` (foreign_key_violation)
- **AND** 删除 agents 行级联清理 agent_members

### Requirement: 迁移 0004_agents 可逆

系统 SHALL 提供 `0004_agents.down.sql` 反向迁移，按依赖顺序 DROP。

#### Scenario: 反向迁移顺序

- **WHEN** 执行 `migrate down 1` 到 0003
- **THEN** SHALL 依序：
  1. `ALTER TABLE agent_members DROP CONSTRAINT fk_agent_members_agent`
  2. DROP TABLE: agent_channels, agent_quotas, agent_memories, agent_mcp_servers, agent_skills, mcp_servers, skills_registry, agent_api_tokens, agents
- **AND** 不破坏 0003 及之前的表

