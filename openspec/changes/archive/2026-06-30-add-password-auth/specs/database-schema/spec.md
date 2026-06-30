## MODIFIED Requirements

### Requirement: users 表

系统 SHALL 创建 `users` 表存储 B 端平台用户主身份，字段与 `docs/design/08-database-schema.md § 8.3.-1` 一致。

系统 SHALL 通过 migration `0015_users_password_hash` 给 `users` 表追加 `username` 与 `password_hash` 两列（均可空），并建立 `username` 的部分唯一索引，以支持用户名密码登录（见 `auth-oidc` spec "用户名密码登录" requirement）。

#### Scenario: 表结构

- **WHEN** 迁移 `0002_identity_and_org.up.sql` 执行
- **THEN** SHALL 创建 `users` 表，字段：
  - `user_id VARCHAR(64) PRIMARY KEY`
  - `display_name VARCHAR(128)`
  - `avatar_url VARCHAR(512)`
  - `is_platform_admin BOOLEAN DEFAULT FALSE NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `last_login_at TIMESTAMPTZ`

#### Scenario: migration 0015 追加密码登录列

- **WHEN** 迁移 `0015_users_password_hash.up.sql` 执行
- **THEN** SHALL 给 `users` 表追加：
  - `username VARCHAR(64)`（可空）
  - `password_hash VARCHAR(128)`（可空）
- **AND** SHALL 创建部分唯一索引 `ix_users_username ON users(username) WHERE username IS NOT NULL`
- **AND** 存量用户行两列均为 NULL，不影响现有 GitHub OIDC 登录

#### Scenario: migration 0015 可逆

- **WHEN** 迁移 `0015_users_password_hash.down.sql` 执行
- **THEN** SHALL 删除索引 `ix_users_username`
- **AND** SHALL 删除列 `password_hash` 与 `username`
- **AND** GitHub OIDC 登录不受影响（已设密用户丢失密码登录能力，需重新设密）
