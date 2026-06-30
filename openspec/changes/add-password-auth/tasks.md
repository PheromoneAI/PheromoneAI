# Implementation Tasks: add-password-auth

## 1. 数据库迁移

- [x] 1.1 创建 `migrations/0015_users_password_hash.up.sql`：`ALTER TABLE users ADD COLUMN username VARCHAR(64), ADD COLUMN password_hash VARCHAR(128);` + `CREATE UNIQUE INDEX ix_users_username ON users(username) WHERE username IS NOT NULL;`
- [x] 1.2 创建 `migrations/0015_users_password_hash.down.sql`：DROP INDEX + DROP COLUMN（可逆）
- [x] 1.3 集成测试验证迁移 up/down 可逆（testcontainers pg），存量用户行两列为 NULL

## 2. 后端类型与 store

- [x] 2.1 `internal/auth/types.go` 的 `User` 结构加 `Username`/`PasswordHash` 字段
- [x] 2.2 sqlc 重新生成（若 users 查询需含新列），或手写 store 方法 `GetUserByUsername(ctx, username)` 返回含 password_hash 的 user
- [x] 2.3 store 加 `UpdateUserProfile(ctx, userID, username, passwordHash, displayName)` 部分更新方法，username 唯一冲突返回可识别错误

## 3. 密码登录端点

- [x] 3.1 `internal/auth/handler.go` 新增 `login` handler，接收 `{ username, password }`，校验字段存在（缺则 400 `invalid_request`）
- [x] 3.2 login handler 调 `GetUserByUsername` → bcrypt 校验 password_hash（用户不存在/password_hash NULL/密码错统一 401 `invalid_credentials`）
- [x] 3.3 登录成功复用现有 signer 签 24h JWT，返回 `{ token }`
- [x] 3.4 `Routes()` 注册 `POST /api/auth/login`（公开组，handler.go:65-69，与 logout 同级）
- [x] 3.5 集成测试：登录成功 / 用户不存在 401 / 密码错 401 / 未设密码 401 / 字段缺失 400

## 4. 更新当前用户资料端点

- [x] 4.1 `internal/auth/handler.go` 新增 `updateMe` handler（PATCH），复用 `userIDFromContext`
- [x] 4.2 接收 `{ username?, password?, display_name? }` 部分 patch；设密码时 bcrypt 哈希；设/改 username 时唯一校验
- [x] 4.3 username 重名（23505）翻成 409 `username_taken`，复用 `isUniqueViolation` 模式
- [x] 4.4 `MeRoute()` 注册 `PATCH /api/auth/me`（JWT 组，handler.go:73-75）
- [x] 4.5 响应返回更新后用户信息（不含 password_hash），复用现有 `me()` 响应结构
- [x] 4.6 集成测试：设用户名密码 / 用户名重复 409 / 改显示名 / 未认证 401

## 5. 验证

- [x] 5.1 `go build ./...` 通过
- [x] 5.2 `go test ./internal/auth/...` 通过（含新增集成测试）
- [x] 5.3 `golangci-lint run` 改动包 0 issue
- [x] 5.4 archive 前跑 `openspec validate add-password-auth --strict` 通过
