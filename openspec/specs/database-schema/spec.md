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

