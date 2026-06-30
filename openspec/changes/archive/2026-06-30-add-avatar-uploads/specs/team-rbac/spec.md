## MODIFIED Requirements

### Requirement: 名称与字段校验

系统 SHALL 在 Team 创建 / 更新前校验 `name` 与 `avatar` 字段格式。`avatar` 允许 http(s) URL 或 `/api/uploads/` 开头的相对路径（由头像上传端点 `add-avatar-uploads` 引入），兼容外部图床与本地上传。

#### Scenario: name 非法

- **WHEN** 提交 `name` 为空、超过 128 字符、或包含 `unicode.IsControl` 字符
- **THEN** 返回 400，错误码 `invalid_team_name`

#### Scenario: avatar 非 URL

- **WHEN** 提交 `avatar` 字段非空且既不是 `http://`/`https://` 开头，也不是 `/api/uploads/` 开头
- **THEN** 返回 400，错误码 `invalid_avatar_url`

#### Scenario: avatar 缺省允许

- **WHEN** 提交 `avatar` 字段为空字符串或未提供
- **THEN** DB 存空字符串，不报错

#### Scenario: avatar 接受上传相对路径

- **WHEN** 提交 `avatar` 为 `/api/uploads/abc.png`（由 POST /api/uploads 返回）
- **THEN** 校验通过，DB 存该相对路径
- **AND** TeamResponse 的 `avatar` 字段返回该相对路径，前端直接作为图片 src 使用

## ADDED Requirements

### Requirement: Team 改名重名友好 409

系统 SHALL 在 Team 更新（PATCH `/api/teams/{tid}`）时，若新 `name` 与其他未软删 Team 冲突（违反部分唯一索引 `ix_teams_name WHERE deleted_at IS NULL`，DB 错误码 23505），返回友好 409 而非原始 DB 错误。与创建 Team（`createTeam`）的 `isUniqueViolation → ErrTeamNameTaken` 转换保持一致。

#### Scenario: 改名重名返回 409

- **WHEN** Team Owner PATCH `/api/teams/{tid}` 提交的 `name` 已被其他未软删 Team 占用
- **THEN** 返回 409，错误码 `team_name_taken`
- **AND** 响应不泄露原始 DB 错误

#### Scenario: 改名为自身当前名允许

- **WHEN** Team Owner PATCH `/api/teams/{tid}` 提交的 `name` 等于该 Team 当前名
- **THEN** 不触发唯一冲突，正常更新（或无变化）返回 200
