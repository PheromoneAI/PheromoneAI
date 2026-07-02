## ADDED Requirements

### Requirement: 头像上传端点

系统 SHALL 提供 `POST /api/uploads`（JWT 保护）端点，接收 multipart `file` 字段，将图片写入对象存储独立 bucket，返回可直接访问的稳定相对路径 URL。

#### Scenario: 上传成功

- **WHEN** POST /api/uploads 带合法 JWT，multipart 含 `file` 字段为 image/* 且 ≤2MB
- **THEN** 系统 SHALL 将文件写入 `pheromoneai-uploads` bucket，key 为 `RandomBase62 + 原扩展名`
- **AND** 返回 200，body 形如 `{ "url": "/api/uploads/{key}" }`

#### Scenario: 非图片类型

- **WHEN** 上传文件 Content-Type 非 image/*
- **THEN** 返回 415，错误码 `unsupported_media_type`

#### Scenario: 超过大小限制

- **WHEN** 上传文件超过 2MB
- **THEN** 返回 413，错误码 `file_too_large`

#### Scenario: 缺少 file 字段

- **WHEN** multipart 无 `file` 字段
- **THEN** 返回 400，错误码 `invalid_request`

#### Scenario: 未认证

- **WHEN** POST /api/uploads 不带 JWT 或 JWT 无效
- **THEN** 返回 401

### Requirement: 头像读取端点

系统 SHALL 提供 `GET /api/uploads/{key}`（**公开，不挂 JWT**）端点，从对象存储读取图片 bytes 返回，URL 永不过期，可安全存入 DB avatar 字段。安全靠 key 不可猜测（RandomBase62 充分长度）+ 仅存头像非敏感数据。

#### Scenario: 读取成功

- **WHEN** GET /api/uploads/{key} 且 key 存在
- **THEN** 返回 200，body 为图片 bytes
- **AND** 响应头设 `Content-Type` 为图片类型
- **AND** 响应头设 `Cache-Control: immutable, max-age=31536000`

#### Scenario: key 不存在

- **WHEN** GET /api/uploads/{key} 且 key 不存在
- **THEN** 返回 404

#### Scenario: 公开访问无需 JWT

- **WHEN** GET /api/uploads/{key} 不带 JWT
- **AND** key 存在
- **THEN** 仍返回 200（登录页/分享页未登录态可展示头像）

## MODIFIED Requirements

### Requirement: 业务路由组装契约

系统 SHALL 在后续业务 proposal 中通过提供 `MountFunc` 函数把业务路由挂到 admin 或 gateway 实例上，admin / gateway 内部各 cmd main 引用对应 MountFunc。路由归属严格按 `openspec/ARCHITECTURE.md` 中的路由归属表执行。

头像上传路由归属：`POST /api/uploads`（JWT 保护）与 `GET /api/uploads/{key}`（公开代理读）均挂在 admin 实例（admin 提供 `MountUploads`），因写端点需 JWT 鉴权、读端点虽公开但与 admin 同进程便于复用 ObjectStore。

#### Scenario: admin 业务路由组装

- **GIVEN** 后续 proposal（如 add-team-management、add-agent-crud-lifecycle）
- **WHEN** 提供 `admin.MountTeams(s, g)`、`admin.MountAgents(s, g)` 等函数
- **THEN** `cmd/admin/main.go` 调用这些函数把路由挂到 admin 实例的 RouterGroup 上
- **AND** SHALL NOT 把这些路由挂到 gateway

#### Scenario: gateway 业务路由组装

- **GIVEN** 后续 proposal（如 add-agent-external-api、add-a2a-protocol）
- **WHEN** 提供 `gateway.MountExternalAPI(s, g)`、`gateway.MountA2A(s, g)` 等函数
- **THEN** `cmd/gateway/main.go` 调用这些函数挂到 gateway 实例
- **AND** SHALL NOT 把这些路由挂到 admin

#### Scenario: 路由跨实例规则

- **WHEN** 任何业务路由满足"JWT + RBAC 鉴权"
- **THEN** 必须挂在 admin 实例（不在 gateway）

- **WHEN** 任何业务路由满足"Bearer/HMAC 或 Service Token 鉴权"或属于公开端点（如 `/share/*`、`/.well-known/*`）
- **THEN** 必须挂在 gateway 实例（不在 admin）

#### Scenario: 头像上传路由归属

- **WHEN** 提供 `admin.MountUploads(s, g)`
- **THEN** `POST /api/uploads` 挂 JWT 保护组，`GET /api/uploads/{key}` 挂公开组
- **AND** 两者均挂在 admin 实例
