## MODIFIED Requirements

### Requirement: B 端用户主表

系统 SHALL 使用 `users` 表存储 B 端平台用户的业务身份，作为所有依赖 `user_id` 的业务表（teams、agents、agent_members、...）的外键来源。

系统 SHALL 支持**同一 user 多种登录方式**：`users` 表的 `username` 与 `password_hash` 均可空。GitHub OIDC 建号时两列为 NULL；用户设置用户名密码后，同一 user 即可同时通过 GitHub 与用户名密码登录，两条登录路径汇到同一 user、享有同样的 team 与权限。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| user_id | VARCHAR(64) | 是 | 内部统一标识，主键，如 `u_xxx` |
| display_name | VARCHAR(128) | 否 | 显示名 |
| avatar_url | VARCHAR(512) | 否 | 头像 URL |
| is_platform_admin | BOOLEAN | 是 | 平台管理员标记，默认 FALSE |
| username | VARCHAR(64) | 否 | 用户名密码登录标识；NULL 表示未启用密码登录。满足部分唯一约束 `WHERE username IS NOT NULL` |
| password_hash | VARCHAR(128) | 否 | bcrypt 密码哈希；NULL 表示未设置密码 |
| created_at | TIMESTAMPTZ | 是 | 创建时间，默认 NOW() |
| last_login_at | TIMESTAMPTZ | 否 | 最后登录时间 |

#### Scenario: 初始化平台管理员

- **WHEN** 系统首次部署运行 DB 迁移
- **THEN** 应在 `users` 表预置一条记录，`is_platform_admin = TRUE`
- **AND** 该用户的 GitHub 身份绑定关系预置在 `user_identities` 表
- **AND** 该管理员通过 GitHub OIDC 登录即获得平台 Admin 权限

#### Scenario: 创建普通用户

- **WHEN** 用户首次通过 OIDC 登录且 `user_identities` 中无匹配
- **THEN** 在 `users` 表插入新行，`user_id` 为新生成的 `u_{8 位随机串}`
- **AND** `is_platform_admin = FALSE`
- **AND** `display_name` 取自 OIDC 返回的 `name` 字段
- **AND** `username` 与 `password_hash` 为 NULL
- **AND** 同时在 `user_identities` 表插入对应身份行

#### Scenario: GitHub 用户设置密码后获得密码登录能力

- **WHEN** 一个 username/password_hash 均为 NULL 的 GitHub 用户通过 `PATCH /api/auth/me` 设置 username 与 password
- **THEN** 该 user 的 `username` 与 `password_hash` 被写入
- **AND** 该 user 此后既可 GitHub OIDC 登录，也可用户名密码登录
- **AND** 两种登录方式签发的 JWT 指向同一 user_id，享有同样的 team 与权限

## ADDED Requirements

### Requirement: 用户名密码登录

系统 SHALL 提供 `POST /api/auth/login` 公开端点（不经过 JWT 中间件），允许已设置用户名密码的 user 通过用户名密码登录并签发 JWT。

#### Scenario: 登录成功

- **WHEN** POST /api/auth/login，body 为 `{ "username": "...", "password": "..." }`
- **AND** username 对应的 user 存在且 `password_hash` 非 NULL
- **AND** bcrypt 校验 password 与 password_hash 匹配
- **THEN** 返回 200，body 形如 `{ "token": "<jwt>" }`
- **AND** JWT 由现有 signer 签发，TTL 24h，与 GitHub OAuth 回调签发路径一致

#### Scenario: 登录失败统一返回 401

- **WHEN** POST /api/auth/login，但 username 不存在、或 password_hash 为 NULL、或密码不匹配
- **THEN** 返回 401，错误码 `invalid_credentials`
- **AND** 响应不区分上述三种失败原因，避免用户名枚举

#### Scenario: 请求字段缺失

- **WHEN** POST /api/auth/login 缺少 username 或 password 字段
- **THEN** 返回 400，错误码 `invalid_request`

### Requirement: 更新当前用户资料

系统 SHALL 提供 `PATCH /api/auth/me`（JWT 保护）端点，允许当前登录用户部分更新自己的 `username`、`password`、`display_name`。所有字段可选，部分 patch。

#### Scenario: 设置用户名与密码

- **WHEN** PATCH /api/auth/me 带合法 JWT，body 为 `{ "username": "zhangsan", "password": "secret" }`
- **THEN** 系统 SHALL 将 username 写入 `users.username`
- **AND** 将 password 经 bcrypt 哈希后写入 `users.password_hash`
- **AND** 返回 200，body 为更新后的用户信息（不含 password_hash）

#### Scenario: 用户名重复

- **WHEN** PATCH /api/auth/me 设置的 username 已被其他 user 占用
- **THEN** 返回 409，错误码 `username_taken`

#### Scenario: 修改显示名

- **WHEN** PATCH /api/auth/me body 为 `{ "display_name": "新名字" }`
- **THEN** 系统 SHALL 更新 `users.display_name`
- **AND** 返回 200，body 为更新后的用户信息

#### Scenario: 未认证

- **WHEN** PATCH /api/auth/me 不带 JWT 或 JWT 无效
- **THEN** 返回 401
