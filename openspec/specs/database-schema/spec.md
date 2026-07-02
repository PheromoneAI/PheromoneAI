# database-schema Specification

## Purpose
TBD - created by archiving change add-schema-identity-org. Update Purpose after archive.
## Requirements
### Requirement: users 表

系统 SHALL 创建 `users` 表存储 B 端平台用户主身份，字段与 `docs/design/08-database-schema.md § 8.3.-1` 一致。

系统 SHALL 支持用户封禁（`is_banned`）与软删（`deleted_at`）：封禁用户禁止登录且现有 JWT 立即失效；软删用户保留外键完整性（其创建的 team/skill/mcp/agent 引用不断），列表不显示，`created_by` 标"已删除用户"。

#### Scenario: 表结构

- **WHEN** 迁移 `0002_identity_and_org.up.sql` 执行
- **THEN** SHALL 创建 `users` 表，字段：
  - `user_id VARCHAR(64) PRIMARY KEY`
  - `display_name VARCHAR(128)`
  - `avatar_url VARCHAR(512)`
  - `is_platform_admin BOOLEAN DEFAULT FALSE NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `last_login_at TIMESTAMPTZ`

#### Scenario: 封禁与软删列（migration 0016）

- **WHEN** 迁移 `0016_hub_review_and_user_ban.up.sql` 执行
- **THEN** SHALL 给 `users` 表加列：
  - `is_banned BOOLEAN DEFAULT FALSE NOT NULL`
  - `banned_at TIMESTAMPTZ`
  - `banned_reason TEXT`
  - `deleted_at TIMESTAMPTZ`
- **AND** 封禁/删除判断 SHALL 同时检查 `is_banned=TRUE` 或 `deleted_at IS NOT NULL`

#### Scenario: 封禁用户登录被拒

- **WHEN** `is_banned=TRUE` 的用户尝试 `POST /api/auth/login` 或 OIDC 回调
- **THEN** 拒绝登录

#### Scenario: 封禁用户 JWT 失效

- **WHEN** `is_banned=TRUE` 的用户携带现有 JWT 访问任意受保护端点
- **THEN** JWT 中间件 SHALL 返回 403 `user_banned`

#### Scenario: 软删保留引用

- **WHEN** Admin 软删某用户（`deleted_at=now`）
- **THEN** 该用户创建的 team/skill/mcp/agent 行 SHALL NOT 被级联删除
- **AND** `created_by` 引用保留，前端显示"已删除用户"

---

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

系统 SHALL 使用 `skills_registry` 表作为全局 Skill Hub，存储 Skill 元数据。系统 SHALL 通过 `status` 字段表达审核生命周期，与 `enabled`（下架开关）分离。

#### Scenario: 表结构（migration 0004 + 0016）

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `skills_registry` 表，含 `skill_id`/`name`(UNIQUE)/`description`/`version`/`skill_source`/`storage_url`/`storage_size`/`storage_sha256`/`license`/`compatibility`/`allowed_tools`/`enabled`/`created_by`/`created_at`/`updated_at` 字段
- **AND** migration 0016 SHALL 加列：`status VARCHAR(16) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','published','rejected'))`、`reviewed_by VARCHAR(64)`、`reviewed_at TIMESTAMPTZ`、`reject_reason TEXT`

#### Scenario: 存量数据回填

- **WHEN** migration 0016 执行
- **THEN** 存量 `enabled=TRUE` 的行 SHALL 置 `status='published'`
- **AND** 存量 `skill_source='builtin'` 的行 SHALL 置 `status='published'`

#### Scenario: down 迁移

- **WHEN** migration 0016 down 执行
- **THEN** SHALL DROP 新增的 4 列（status 回填不可逆，down 仅删列）

---

### Requirement: mcp_servers 表

系统 SHALL 使用 `mcp_servers` 表作为全局 MCP Server Hub。系统 SHALL 通过 `status` 字段表达审核生命周期，`pending` 状态 SHALL NOT 被 Worker 加载。

#### Scenario: 表结构（migration 0004 + 0016）

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `mcp_servers` 表，含 `mcp_server_id`/`name`(UNIQUE)/`description`/`transport_type`/`command`/`args`/`env`/`server_url`/`headers`/`oauth_config`/`callback_enabled`/`callback_param_name`/`tool_search_enabled`/`enabled`/`created_by`/`created_at`/`updated_at` 字段
- **AND** migration 0016 SHALL 加列：`status VARCHAR(16) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','published','rejected'))`、`reviewed_by VARCHAR(64)`、`reviewed_at TIMESTAMPTZ`、`reject_reason TEXT`
- **AND** migration 0016 SHALL 加 `created_by VARCHAR(64)` 列（若 0004 未建）

#### Scenario: 存量数据回填

- **WHEN** migration 0016 执行
- **THEN** 存量 `enabled=TRUE` 的行 SHALL 置 `status='published'`

#### Scenario: down 迁移

- **WHEN** migration 0016 down 执行
- **THEN** SHALL DROP 新增列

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

### Requirement: runs 表完整 DDL

系统 SHALL 创建 `runs` 表，含 Worker 调度字段、A2A 字段、Token 计量字段，结构对齐 `docs/design/08-database-schema.md § 8.4.1`。

#### Scenario: 表结构

- **WHEN** 迁移 `0005_runs_and_runtime.up.sql` 执行
- **THEN** SHALL 创建 `runs`，字段至少含：
  - 主键归属：`run_id VARCHAR(64) PRIMARY KEY`、`thread_id VARCHAR(64) NOT NULL`、`assistant_id VARCHAR(64) NOT NULL`
  - 调用方：`user_id VARCHAR(64)`、`uid VARCHAR(64)`、`source VARCHAR(32) NOT NULL DEFAULT 'web'`
  - I/O：`input JSONB NOT NULL DEFAULT '{}'::jsonb`、`output JSONB`、`metadata_json JSONB NOT NULL DEFAULT '{}'::jsonb`
  - 生命周期：`status VARCHAR(16) NOT NULL DEFAULT 'pending'`、`error_message TEXT`
  - Worker：`worker_id VARCHAR(128)`、`last_heartbeat_time TIMESTAMPTZ`、`priority INTEGER DEFAULT 0 NOT NULL`
  - A2A：`caller_agent_id VARCHAR(64)`、`caller_run_id VARCHAR(64)`、`a2a_session_id VARCHAR(64)`、`a2a_wait_mode BOOLEAN`
  - 计量：`input_tokens INTEGER DEFAULT 0 NOT NULL`、`output_tokens INTEGER DEFAULT 0 NOT NULL`、`total_tokens INTEGER DEFAULT 0 NOT NULL`、`duration_ms BIGINT DEFAULT 0 NOT NULL`
  - 时间戳：`created_at`、`updated_at`、`started_at`、`completed_at`

#### Scenario: CHECK 约束

- **WHEN** 检查 runs 表约束
- **THEN** 包含：
  - CHECK `status IN ('pending','running','success','failed','cancelled','timeout','interrupted')`
  - CHECK `source IN ('web','api','feishu','dingtalk','wecom','a2a','eval','sandbox','kafka')`

#### Scenario: 索引

- **WHEN** 迁移完成
- **THEN** 存在索引：
  - `ix_runs_fetch (priority DESC, created_at) WHERE status = 'pending'`
  - `ix_runs_heartbeat (last_heartbeat_time) WHERE status = 'running'`
  - `ix_runs_thread (thread_id, created_at DESC)`
  - `ix_runs_assistant (assistant_id, created_at DESC)`
  - `ix_runs_caller (caller_run_id) WHERE caller_run_id IS NOT NULL`
  - `ix_runs_a2a_session (a2a_session_id) WHERE a2a_session_id IS NOT NULL`
  - `ix_runs_eval ((metadata_json->>'eval')) WHERE metadata_json ? 'eval'`

#### Scenario: assistant_id 不加 FK

- **GIVEN** runs 表定义
- **THEN** SHALL NOT 对 `assistant_id` 字段添加外键到 `agents`
- **AND** 保留运营审计（即使 Agent 被删除）的能力

### Requirement: threads_meta 表

系统 SHALL 创建 `threads_meta` 表存储 thread 元数据，支持按用户、Agent、类型多维查询。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `threads_meta` 含字段：
  - `thread_id VARCHAR(64) PRIMARY KEY`
  - `assistant_id VARCHAR(64) NOT NULL`
  - `user_id VARCHAR(64)`、`uid VARCHAR(64)`
  - `thread_type VARCHAR(32) NOT NULL DEFAULT 'user'`
  - `parent_agent_id VARCHAR(64)`
  - `title VARCHAR(256)`
  - `metadata_json JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `created_at`、`updated_at`、`last_run_at`
- **AND** CHECK `thread_type IN ('user','a2a_session','channel','eval','sandbox')`

#### Scenario: 索引

- **WHEN** 迁移完成
- **THEN** 存在：
  - `ix_threads_assistant (assistant_id, last_run_at DESC)`
  - `ix_threads_user (user_id, last_run_at DESC) WHERE user_id IS NOT NULL`
  - `ix_threads_uid (uid, last_run_at DESC) WHERE uid IS NOT NULL`
  - `ix_threads_type (thread_type) WHERE thread_type != 'user'`

### Requirement: run_events 表

系统 SHALL 创建 `run_events` 表用于事件审计与历史回看，不加 run_id FK 以允许独立的保留策略。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `run_events`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`（无 FK）
  - `thread_id VARCHAR(64) NOT NULL`
  - `event_type VARCHAR(32) NOT NULL`
  - `payload JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `seq BIGINT NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
- **AND** CHECK `event_type IN ('token','thinking','tool_call','tool_result','error','end','interrupt','resume','quota_warn')`
- **AND** 索引 `ix_run_events_run (run_id, seq)` 和 `ix_run_events_thread (thread_id, created_at DESC)`

### Requirement: feedback 表

系统 SHALL 创建 `feedback` 表收集用户对 run 输出的评价。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `feedback`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`
  - `thread_id VARCHAR(64) NOT NULL`
  - `assistant_id VARCHAR(64) NOT NULL`
  - `rating SMALLINT`
  - `comment TEXT`
  - `tags JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `user_id VARCHAR(64)`、`uid VARCHAR(64)`
  - `created_at`
- **AND** CHECK `rating IS NULL OR rating BETWEEN 1 AND 5`
- **AND** 索引 `ix_feedback_run (run_id)` 和 `ix_feedback_assistant (assistant_id, created_at DESC)`

### Requirement: run_approvals 表（HITL）

系统 SHALL 创建 `run_approvals` 表存储 Human-in-the-Loop 审批记录。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `run_approvals`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`
  - `thread_id VARCHAR(64) NOT NULL`
  - `tool_name VARCHAR(128) NOT NULL`
  - `tool_input JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - `approver_uid VARCHAR(64)`
  - `approver_source VARCHAR(32)`
  - `modified_input JSONB`
  - `comment TEXT`
  - `requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
  - `resolved_at TIMESTAMPTZ`
  - `agent_id VARCHAR(64) NOT NULL`
- **AND** CHECK `status IN ('pending','approved','rejected','modified')`
- **AND** 索引：
  - `ix_approvals_run (run_id)`
  - `ix_approvals_agent (agent_id, requested_at DESC)`
  - `ix_approvals_uid (approver_uid, requested_at DESC)`
  - `ix_approvals_pending (status) WHERE status = 'pending'`

### Requirement: thread_data 表

系统 SHALL 创建 `thread_data` 表存储 thread 工作区元数据（实际文件在 PV）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `thread_data`：
  - `thread_id VARCHAR(64) NOT NULL PRIMARY KEY`
  - `uid VARCHAR(64) NOT NULL`
  - `workspace_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `uploaded_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `output_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `created_at`、`updated_at`
- **AND** 索引 `ix_thread_data_uid (uid)`

### Requirement: company_config 表与种子数据

系统 SHALL 创建 `company_config` 表存储实例级配置，并预置默认配置项。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `company_config`：
  - `config_key VARCHAR(128) PRIMARY KEY`
  - `config_value JSONB NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `updated_by VARCHAR(64)`

#### Scenario: 种子数据

- **WHEN** 迁移执行
- **THEN** 至少 INSERT 以下行：
  - `('default_model', 'null'::jsonb, 'Platform default model_id')`
  - `('max_concurrent_subagents', '3'::jsonb, '...')`
  - `('memory_retention_days', '90'::jsonb, '...')`
  - `('session_idle_timeout_hours', '24'::jsonb, '...')`
  - `('agent_delete_retention_days', '30'::jsonb, '...')`

### Requirement: 迁移 0005_runs_and_runtime 可逆

系统 SHALL 提供 `0005_runs_and_runtime.down.sql` 反向 DROP。

#### Scenario: 反向迁移

- **WHEN** 执行 `migrate down 1` 到 0004
- **THEN** 依序 DROP：
  - company_config
  - thread_data
  - run_approvals
  - feedback
  - run_events
  - threads_meta
  - runs
- **AND** 不破坏 0004 及之前的表

### Requirement: Advisory Lock 抢任务 SQL 可执行

系统 SHALL 在迁移完成后允许 Worker 通过 D5 §5.4 中的 SQL（`SELECT ... FROM runs ... FOR UPDATE SKIP LOCKED`）抢任务。

#### Scenario: 抢任务 SQL 执行

- **GIVEN** 0005 迁移完成
- **WHEN** 执行 D5 §5.4 完整 CTE SQL
- **THEN** SHALL 返回最多一行（或 0 行）
- **AND** 不产生 SQL 语法错误

### Requirement: eval_templates 表

系统 SHALL 创建 `eval_templates` 表存储评估模板，含平台预置（`source='builtin'`）和用户自定义（`source='user'` / `'organization'`）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_templates`：
  - `template_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `category VARCHAR(64) NOT NULL`
  - `source VARCHAR(16) NOT NULL DEFAULT 'builtin'`
  - `created_by VARCHAR(64)`
  - `created_at`、`updated_at`
  - `scenario_json JSONB NOT NULL`
  - `usage_count INTEGER DEFAULT 0 NOT NULL`
  - `deleted_at TIMESTAMPTZ`
- **AND** CHECK `source IN ('builtin','user','organization')`
- **AND** 索引 `ix_eval_templates_category (category) WHERE deleted_at IS NULL` 和 `ix_eval_templates_source (source, created_by) WHERE deleted_at IS NULL`

### Requirement: eval_scenarios 表

系统 SHALL 创建 `eval_scenarios` 表，含 `steps_json` 和 `var_sets` JSONB 字段（测试用例与步骤内嵌不拆表）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_scenarios`：
  - `scenario_id VARCHAR(64) PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `template_id VARCHAR(64)`（不加 FK，模板可独立删除）
  - `eval_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `var_sets JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `steps_json JSONB NOT NULL`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at`、`updated_at`、`deleted_at`
- **AND** 索引 `ix_eval_scenarios_agent (agent_id) WHERE deleted_at IS NULL` 和 `ix_eval_scenarios_created_by (created_by)`

### Requirement: eval_runs 表

系统 SHALL 创建 `eval_runs` 表记录一次评估运行的快照配置与聚合结果。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_runs`：
  - `eval_run_id VARCHAR(64) PRIMARY KEY`
  - `scenario_id VARCHAR(64) NOT NULL REFERENCES eval_scenarios(scenario_id) ON DELETE CASCADE`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `snapshot_config JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - 统计字段：`total_test_cases`、`passed_test_cases`、`failed_test_cases`、`error_test_cases`、`total_steps`、`passed_steps`、`failed_steps`、`total_tokens INTEGER DEFAULT 0`、`total_duration_ms BIGINT DEFAULT 0`、`avg_latency_ms FLOAT DEFAULT 0`
  - `production_run_ids JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `started_at`、`completed_at`、`created_by`、`created_at`
- **AND** CHECK `status IN ('pending','running','completed','failed','cancelled')`
- **AND** 索引：`ix_eval_runs_scenario (scenario_id, created_at DESC)`、`ix_eval_runs_agent (agent_id, created_at DESC)`、`ix_eval_runs_status (status) WHERE status IN ('pending','running')`

### Requirement: eval_run_results 表

系统 SHALL 创建 `eval_run_results` 表，每个测试用例对应一行。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_run_results`：
  - `result_id VARCHAR(64) PRIMARY KEY`
  - `eval_run_id VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE`
  - `test_index INTEGER NOT NULL`
  - `input_vars JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - 统计字段：total_steps / passed_steps / failed_steps / total_tokens / duration_ms
  - `thread_id VARCHAR(64)`、`started_at`、`completed_at`
  - UNIQUE `(eval_run_id, test_index)`
- **AND** CHECK `status IN ('pending','running','passed','failed','error')`
- **AND** 索引 `ix_eval_run_results_run (eval_run_id)`

### Requirement: eval_step_results 表

系统 SHALL 创建 `eval_step_results` 表，每个步骤对应一行，断言结果以 JSONB 形式存储。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_step_results`：
  - `step_result_id VARCHAR(64) PRIMARY KEY`
  - `result_id VARCHAR(64) NOT NULL REFERENCES eval_run_results(result_id) ON DELETE CASCADE`
  - `step_order INTEGER NOT NULL`
  - `step_description TEXT DEFAULT '' NOT NULL`
  - `user_message TEXT DEFAULT '' NOT NULL`
  - `tool_calls_json JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `ai_output TEXT DEFAULT '' NOT NULL`
  - Token 字段：input_tokens / output_tokens / total_tokens / latency_ms
  - `llm_judge_scores JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `assertion_results JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - `error_message TEXT`、`started_at`、`completed_at`
  - UNIQUE `(result_id, step_order)`
- **AND** CHECK `status IN ('pending','running','passed','failed','error')`
- **AND** 索引 `ix_eval_step_results_result (result_id)`

### Requirement: eval_share_links 表

系统 SHALL 创建 `eval_share_links` 表存储无登录分享链接，含过期时间与可选密码保护。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_share_links`：
  - `share_token VARCHAR(64) PRIMARY KEY`
  - `eval_run_id VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `expires_at TIMESTAMPTZ NOT NULL`
  - `access_count INTEGER DEFAULT 0 NOT NULL`
  - `last_accessed_at TIMESTAMPTZ`
  - `require_password BOOLEAN DEFAULT FALSE NOT NULL`
  - `password_hash VARCHAR(128)`
- **AND** 索引 `ix_eval_share_expires (expires_at)` 和 `ix_eval_share_run (eval_run_id)`

### Requirement: 评估模板种子

系统 SHALL 通过种子迁移 `0007_seed_eval_templates.up.sql` 预置至少 3 个 builtin 模板。

#### Scenario: 种子数据

- **WHEN** 迁移执行
- **THEN** `eval_templates` 表至少含：
  - `template_id='tpl-builtin-happy-path'`、name='内容改写全流程'、source='builtin'
  - `template_id='tpl-builtin-boundary'`、name='边界拒绝测试'、source='builtin'
  - `template_id='tpl-builtin-retry'`、name='敏感词自动重试'、source='builtin'
- **AND** 每条 `scenario_json` 含合法的 steps 数组（含 assertions）

### Requirement: platform_channels 与 channel_routes 占位表

系统 SHALL 创建 v0.2 IM 渠道用的 `platform_channels` 和 `channel_routes` 占位表，v0.1 不读不写。

#### Scenario: platform_channels 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `platform_channels`：
  - `channel_type VARCHAR(32) PRIMARY KEY`
  - `credential_json JSONB NOT NULL`
  - `enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `created_at`、`updated_at`
- **AND** 表注释 "v0.2 reserved, do not insert in v0.1"

#### Scenario: channel_routes 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `channel_routes`：
  - `id BIGSERIAL PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `channel_type VARCHAR(32) NOT NULL REFERENCES platform_channels(channel_type)`
  - `route_key VARCHAR(256) NOT NULL`
  - `route_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `is_default BOOLEAN DEFAULT FALSE NOT NULL`
  - `created_at`
  - UNIQUE `(channel_type, route_key)`
- **AND** 索引 `ix_routes_agent (agent_id)`

### Requirement: 迁移 0006/0007 可逆

系统 SHALL 提供 `0006_eval_and_channels.down.sql` 和 `0007_seed_eval_templates.down.sql` 反向操作。

#### Scenario: 反向迁移

- **WHEN** 执行 `migrate down 2`
- **THEN** 0007 down：DELETE 三条种子模板
- **AND** 0006 down：DROP TABLE channel_routes, platform_channels, eval_share_links, eval_step_results, eval_run_results, eval_runs, eval_scenarios, eval_templates
- **AND** 不破坏 0005 及之前的表

### Requirement: 集成测试覆盖（0006/0007）

系统 SHALL 通过 `test/migrations/eval_test.go` 验证本批迁移。

#### Scenario: 测试要点

- **WHEN** 集成测试运行
- **THEN** 验证：
  - 完整 up + down 可逆
  - CHECK 约束生效（status、source）
  - CASCADE 行为（删除 eval_run 触发 eval_run_results 和 eval_step_results 级联清理）
  - 预置 3 个模板存在

