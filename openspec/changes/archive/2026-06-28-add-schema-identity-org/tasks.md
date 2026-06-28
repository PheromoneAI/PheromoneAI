# Tasks

## 1. 编写迁移文件

- [x] 1.1 `migrations/0002_identity_and_org.up.sql` 严格按 D8 §8.3.-1 / §8.3.0 / §8.3.0b / §8.3.8 创建：
  - `users`：user_id PK, display_name, avatar_url, is_platform_admin, created_at, last_login_at
  - `user_identities`：id SERIAL PK, user_id FK CASCADE, provider, subject, display_name, linked_at, UNIQUE(provider, subject)
  - `user_mappings`：id SERIAL PK, uid, source, source_user_id, display_name, linked_at, linked_by, metadata JSONB, UNIQUE(source, source_user_id), UNIQUE(uid, source)
  - `teams`：team_id PK, name, description, avatar, created_by, created_at, updated_at, deleted_at
  - `team_members`：team_id FK CASCADE, user_id FK, role, joined_at, PK(team_id, user_id)
  - `agent_members`：agent_id FK CASCADE（暂时不创建外键约束，因为 agents 表后续创建；用 deferred FK 或先不约束）
  - 创建对应索引：`ix_user_identities_user`、`ix_user_mappings_uid`、`ix_team_members_user`、`ix_agent_members_user`
- [x] 1.2 处理 agent_members 的外键问题：
  - 选项 A：本迁移先不加 agents 外键，由后续 schema-agents proposal 通过 ALTER 加上
  - 选项 B：本迁移完全不创建 agent_members（移到 schema-agents proposal）
  - **采纳 A**：保持身份/RBAC 表聚集在本迁移，agents 创建后再补 FK

- [x] 1.3 `migrations/0002_identity_and_org.down.sql`：按反向依赖顺序 DROP：
  - agent_members → team_members → teams → user_mappings → user_identities → users
- [x] 1.4 添加表注释（COMMENT ON TABLE / COLUMN），便于 DBA review

## 2. role 字段约束

- [x] 2.1 `team_members.role` 添加 CHECK 约束：`role IN ('owner','admin','member')`
- [x] 2.2 `agent_members.role` 添加 CHECK 约束：`role IN ('admin','write','read')`

## 3. 平台管理员预置

- [x] 3.1 创建 `migrations/0003_seed_platform_admin.up.sql`：
  - INSERT INTO users 一条 `user_id='u_admin'` `is_platform_admin=TRUE`
  - 不绑定 user_identities（首次部署后通过 OIDC 登录补绑）
- [x] 3.2 `0003_seed_platform_admin.down.sql`：DELETE 该行

## 4. sqlc 配置

- [x] 4.1 `internal/store/pg/queries/users.sql` 占位（仅一行 `-- placeholder, queries added in later proposals`）
- [x] 4.2 `internal/store/pg/queries/teams.sql` 占位

## 5. 集成测试

- [x] 5.1 `test/migrations/identity_test.go`：用 testcontainers 起 PG，跑 migrate up + down，验证：
  - up 后所有表存在且字段匹配
  - users 含一条 is_platform_admin 记录
  - down 后表全部消失（除 0001 init 创建的 extension）
- [x] 5.2 测试唯一约束：插入两条 (provider='github', subject='123') 应失败

## 6. 文档

- [x] 6.1 更新 `docs/operations.md` 数据库段：列出本批表用途
