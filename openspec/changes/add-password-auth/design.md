## Context

当前 `auth-oidc` 只支持 GitHub OIDC 登录。`users` 表（migration 0002）无 `username`/`password_hash` 列。本次为登录页重设计（`redesign-web-login`）提供后端密码登录能力。

身份模型决策（模型 A）：**一个 user 多种登录方式**。GitHub 建号时 username/password_hash 为 NULL；用户在设置页设密后同一 user 即可密码登录。两条登录路径汇到同一 user、同样的 team/权限。不引入"两个账号合并"问题。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.1。

## Goals / Non-Goals

**Goals:**
- `users` 表支持可选 username + password_hash。
- `POST /api/auth/login` 密码登录，bcrypt 校验，签 JWT。
- `PATCH /api/auth/me` 支持设/改 username、password、display_name。
- 同一 user 既可 GitHub 又可密码登录。

**Non-Goals:**
- 用户名密码直接注册（建号仍走 GitHub OIDC）。
- 忘记密码邮件重置（需 SMTP 基础设施，后续）。
- 前端（登录页表单、用户设置页设密入口分别在 `redesign-web-login`、`redesign-web-forms-and-avatar`）。

## Decisions

### 决策 1：身份模型 A（一个 user 多种登录方式）而非 B（独立账号绑定合并）

- **选 A**：`users` 加 `username UNIQUE NULL` + `password_hash NULL`。GitHub 用户设密后填上两列，即获得密码登录能力。
- **理由**：避免"两个账号"中间态和绑定合并复杂度。`user_identities` 表本就支持多 provider 绑定同一 user_id，密码登录是 user 表上的本地凭证，与 OIDC 身份正交。
- **替代 B（独立账号 + 绑定）**：拒绝。有"两个账号"中间态，UX 差。

### 决策 2：username 部分唯一索引（WHERE username IS NOT NULL）

- PostgreSQL `NULL` 在 UNIQUE 约束下不冲突（多个 NULL 允许），但显式用部分唯一索引 `WHERE username IS NOT NULL` 更清晰、与 teams 名称唯一索引（`WHERE deleted_at IS NULL`）风格一致。
- 重名时 DB 返回 23505，handler 翻成 409 `username_taken`（复用 `isUniqueViolation` 模式）。

### 决策 3：bcrypt cost 10

- 与 `migrations/0006_eval_and_channels.up.sql` 的 bcrypt 风格一致。`golang.org/x/crypto/bcrypt` 已在 go.mod。

### 决策 4：登录失败统一 401 invalid_credentials

- 不区分"用户不存在"/"密码错"/"未设密码"，避免用户名枚举。三种情况都返回 401 `invalid_credentials`。

### 决策 5：JWT 签发复用现有 signer

- 密码登录成功后复用 `internal/auth` 现有 signer 签 24h TTL JWT，与 GitHub OAuth 回调签发路径一致。前端 AuthCallback 不变。

### 决策 6：PATCH /api/auth/me 部分更新

- 请求体 `{ username?, password?, display_name? }` 全可选，部分 patch。设密码时 bcrypt 写 password_hash；设/改 username 时唯一校验。复用现有 `MeRoute()` JWT 组（handler.go:73-75）和 `userIDFromContext`。

## Risks / Trade-offs

- [用户名枚举] → 登录失败统一 401 不区分原因；设密时 username 重名返回 409（不可避免，需告知用户名已占）。
- [密码强度] → 本次不强制复杂度策略（后续可在 PATCH 加校验）；bcrypt cost 10 提供基础保护。
- [migration 加列对现有数据] → 两列均可空，存量 GitHub 用户全 NULL，无数据迁移负担。down 直接 DROP COLUMN。
- [同一 user 两种登录方式混淆] → 文档与 spec 明确"同一 user"，前端设置页回显当前用户名避免重复设置。

## Migration Plan

1. migration `0015_users_password_hash.up.sql`：`ALTER TABLE users ADD COLUMN username VARCHAR(64), ADD COLUMN password_hash VARCHAR(128);` + `CREATE UNIQUE INDEX ix_users_username ON users(username) WHERE username IS NOT NULL;`
2. down `0015_users_password_hash.down.sql`：`DROP INDEX IF EXISTS ix_users_username; ALTER TABLE users DROP COLUMN password_hash, DROP COLUMN username;`
3. 部署顺序：先跑 migration（加列不影响现有登录），再上线后端代码（login + PATCH me）。
4. 回滚：down migration 删列（已设密的用户丢失密码登录能力，需重新设密；GitHub 登录不受影响）。

## Open Questions

无。设密入口的前端落在 `redesign-web-forms-and-avatar`，本 change 只提供后端端点。
