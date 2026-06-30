## MODIFIED Requirements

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
