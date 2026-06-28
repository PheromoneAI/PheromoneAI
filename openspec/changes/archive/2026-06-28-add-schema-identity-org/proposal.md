# Change: 身份与组织 Schema

## Why

身份是所有业务表的依赖根。先把 B 端用户（`users` + `user_identities`）、C 端用户（`user_mappings`）、Team 体系（`teams` + `team_members` + `agent_members`）落到数据库，认证 / RBAC / Agent CRUD 才能开工。本 proposal 仅定义 schema，不写业务逻辑。

## What Changes

- 新增能力 `database-schema`（首批表）
- 新建 6 张表：`users`、`user_identities`、`user_mappings`、`teams`、`team_members`、`agent_members`
- DDL 严格对齐 `docs/design/08-database-schema.md § 8.3.-1 / § 8.3.0 / § 8.3.0b / § 8.3.8` 和 `docs/design/03-oidc-authentication.md`
- 提供 `migrations/0002_identity_and_org.up.sql` 与 `.down.sql`
- 提供 sqlc query 占位文件（业务查询由后续 proposal 添加）
- 提供集成测试验证迁移可逆

## Impact

- 影响 spec：新增 `database-schema`（首个 schema delta）
- 影响代码：
  - 新增 `migrations/0002_identity_and_org.up.sql`、`0002_identity_and_org.down.sql`
  - 新增 `internal/store/pg/queries/users.sql` 占位（含一行注释，避免空文件被 sqlc 跳过）
  - 新增集成测试 `test/migrations/identity_test.go`

## Dependencies

- `bootstrap-postgres-and-redis`（迁移工具与 PG 客户端就绪）

## Non-goals

- 不实现 OIDC 流程（由 `add-oidc-github-login`）
- 不实现 RBAC 中间件（由 `add-rbac-middleware`）
- 不实现 Team CRUD API（由 `add-team-management`）
