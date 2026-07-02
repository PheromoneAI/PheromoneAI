## Why

当前 Team/Agent 头像字段是纯 URL 输入框，用户需自己托管图片再粘贴链接，体验差。用户头像只能用 GitHub OAuth 头像，无法更换。需要一个后端上传接口，前端上传图片后返回可直接访问的稳定 URL。这是 `redesign-web-forms-and-avatar`（前端 AvatarUploader 组件 + 用户设置页换头像）的后端依赖。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.4。

## What Changes

- 新增 `POST /api/uploads`（JWT 保护）：接收 multipart `file`，校验 image/* + ≤2MB，写 MinIO 独立 bucket `pheromoneai-uploads`，返回 `{ url: "/api/uploads/{key}" }`。key = RandomBase62 + 原扩展名。
- 新增 `GET /api/uploads/{key}`（**公开，不挂 JWT**，靠 key 不可猜测保护）：从 MinIO 读 bytes 返回，设 `Content-Type` + `Cache-Control: immutable, max-age=31536000`。URL 永不过期，可安全存入 DB avatar 字段。
- 扩展 `PATCH /api/auth/me`（JWT）支持 `avatar` 字段（写 `users.avatar_url`）。注：username/password/display_name 的扩展在 `add-password-auth` change；本 change 只加 avatar 维度，两者合并到同一端点。
- **独立 bucket `pheromoneai-uploads`**：与 `pheromoneai-skills`（skill 内容）隔离，避免 skill 内容暴露风险，且上传图可设长缓存。
- **avatar 字段校验放宽**：`ValidateAvatar`（team/agent types.go）允许 http(s) URL **或** `/api/uploads/` 开头相对路径。`AvatarMaxLen=512` 够用。
- **附带修复**：Team `updateTeam` 补 `isUniqueViolation → ErrTeamNameTaken(409)` 转换（create 有、update 缺）。

## Capabilities

### New Capabilities
<!-- 无新增 capability，全部修改现有 -->

### Modified Capabilities
- `http-server`: 新增上传端点路由 `POST /api/uploads`（JWT）+ `GET /api/uploads/{key}`（公开代理读）的组装契约。
- `auth-oidc`: `PATCH /api/auth/me` 扩展支持 `avatar` 字段；avatar 校验放宽允许 `/api/uploads/` 相对路径。
- `plugin-system`: ObjectStore 配置新增独立 `uploads_bucket`（与 skills bucket 隔离）。
- `team-rbac`: Team `updateTeam` 重名返回友好 409（补 isUniqueViolation 转换）；Team/Agent avatar 校验放宽。

## Impact

- **后端代码**：`internal/upload/`（新包：handler + 路由）、`internal/storage`（复用 ObjectStore，新增 uploads bucket 配置）、`internal/auth/handler.go`（PATCH me 加 avatar）、`internal/team/handler.go`（updateTeam 409 修复）、`internal/team/types.go` + `internal/agent/types.go`（ValidateAvatar 放宽）、`internal/config/config.go`（ObjectStoreConfig 加 uploads bucket）。
- **存储**：MinIO 新 bucket `pheromoneai-uploads`，复用 `NewMinIOStore` AutoCreate。
- **API**：新增 `POST /api/uploads`、`GET /api/uploads/{key}`，扩展 `PATCH /api/auth/me`。
- **配置**：`configs/*.yaml` 加 `uploads_bucket`（默认 `pheromoneai-uploads`）。
- **前端**：本 change 不含前端；`redesign-web-forms-and-avatar` 依赖本 change 的上传端点。
