## MODIFIED Requirements

### Requirement: 当前用户端点

系统 SHALL 提供 `GET /api/auth/me` 返回当前登录用户信息（不含敏感字段），并提供 `PATCH /api/auth/me`（JWT 保护）允许当前用户更新自己的 `avatar`（以及 `add-password-auth` change 引入的 `username`/`password`/`display_name`，本 change 只约束 `avatar` 维度）。

#### Scenario: 成功返回

- **WHEN** GET /api/auth/me 带合法 JWT
- **THEN** 返回 200，body 形如：
```json
{
  "user_id": "u_xxx",
  "display_name": "Zhang San",
  "avatar_url": "https://...",
  "is_platform_admin": false,
  "identities": [
    {"provider": "github", "subject": "12345", "display_name": "zhangsan"}
  ]
}
```

#### Scenario: 更新头像

- **WHEN** PATCH /api/auth/me 带合法 JWT，body 为 `{ "avatar": "/api/uploads/abc.png" }`
- **AND** avatar 为空、http(s) URL、或 `/api/uploads/` 开头相对路径
- **THEN** 系统 SHALL 更新 `users.avatar_url`
- **AND** 返回 200，body 为更新后的用户信息

#### Scenario: avatar 校验失败

- **WHEN** PATCH /api/auth/me 提交的 avatar 非空且既非 http(s) URL 也非 `/api/uploads/` 开头
- **THEN** 返回 400，错误码 `invalid_avatar_url`

#### Scenario: 未认证

- **WHEN** PATCH /api/auth/me 不带 JWT 或 JWT 无效
- **THEN** 返回 401
