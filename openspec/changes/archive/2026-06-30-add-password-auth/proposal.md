## Why

当前 B 端用户只能通过 GitHub OIDC 登录，没有用户名密码登录方式。运营/开发者需要一个不依赖 GitHub 的登录途径，且同一个用户应能同时支持 GitHub 和密码两种登录方式（而非两个账号）。这是登录页 Apple 风格重设计（`redesign-web-login` change）的后端依赖。

完整设计背景见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.1。

## What Changes

- `users` 表新增 `username VARCHAR(64)`（可空，部分唯一索引 `WHERE username IS NOT NULL`）和 `password_hash VARCHAR(128)`（可空）两列。NULL 表示该登录方式未启用。
- 新增 `POST /api/auth/login` 公开端点：接收 `{ username, password }`，按 username 查 user，bcrypt 校验 password_hash，签发 JWT（复用现有 signer，24h TTL）。
- 扩展 `PATCH /api/auth/me`（JWT 保护）：支持设置/修改 `username`（唯一校验，重名 409 `username_taken`）和 `password`（bcrypt 写入 password_hash），以及 `display_name`。
- 身份模型：**一个 user 多种登录方式**。GitHub OIDC 建号时 username/password_hash 为 NULL；用户在设置页设置用户名密码后，同一 user 即可密码登录。两条登录路径汇到同一 user、同样的 team/权限。
- migration `0015_users_password_hash.up.sql` 新增两列 + 部分唯一索引。

本次**不做**：用户名密码直接注册（建号仍走 GitHub OIDC）、忘记密码邮件重置。

## Capabilities

### New Capabilities
<!-- 无新增 capability，全部是对现有 auth-oidc / database-schema 的修改 -->

### Modified Capabilities
- `auth-oidc`: users 表新增 username/password_hash 列；新增 POST /api/auth/login 密码登录端点；扩展 PATCH /api/auth/me 支持设/改 username/password/display_name；同一 user 多登录方式的身份模型。
- `database-schema`: migration 0015 给 users 表加 username + password_hash 列及部分唯一索引。

## Impact

- **后端代码**：`internal/auth/`（handler 加 login + PATCH me 扩展、types.go User 结构加字段、store 查询 by username）、`internal/auth/binding.go`（BindOrCreate 不变，OIDC 建号仍 NULL）、bcrypt 依赖（golang.org/x/crypto/bcrypt，已在依赖中）。
- **数据库**：migration 0015，users 表加列 + 索引。
- **API**：新增 `POST /api/auth/login`（公开）、扩展 `PATCH /api/auth/me`（JWT）。
- **配置**：无新增（复用现有 JWT_SECRET）。
- **前端**：本 change 不含前端；`redesign-web-login`（登录页密码表单）和 `redesign-web-forms-and-avatar`（用户设置页设密入口）依赖本 change 的后端端点。
