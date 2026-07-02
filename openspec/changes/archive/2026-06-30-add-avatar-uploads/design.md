## Context

Team/Agent 表已有 `avatar VARCHAR(512)` 字段（校验 http(s) URL），前端是纯 URL 输入框。用户 `avatar_url` 来自 GitHub OAuth。MinIO 封装 `internal/storage.ObjectStore`（Put/Get/Delete）返回内部 `s3://` 句柄，无私有访问通路，skill 内容靠服务端代理读。无通用上传端点。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.4。

## Goals / Non-Goals

**Goals:**
- `POST /api/uploads` 上传图片返回稳定可访问 URL。
- `GET /api/uploads/{key}` 公开代理读，URL 永不过期可存 DB。
- 独立 bucket 与 skill 内容隔离。
- `PATCH /api/auth/me` 支持改 avatar。
- avatar 校验放宽允许 `/api/uploads/` 相对路径。
- 修复 updateTeam 重名 409。

**Non-Goals:**
- presigned URL（B 方案选服务端代理读，URL 不过期更稳定）。
- public bucket（破坏 skill 存储安全，需分离 bucket 才安全，已选独立 bucket + 代理读）。
- 前端 AvatarUploader 组件（`redesign-web-forms-and-avatar`）。
- 图片裁剪/压缩（后续）。

## Decisions

### 决策 1：服务端代理读（B 方案）而非 presigned URL / public bucket

- **选 B**：`GET /api/uploads/{key}` 后端从 MinIO 读 bytes 返回，返回稳定路径 `/api/uploads/{key}`。
- **理由**：URL 永不过期，存 DB 稳定可靠；bucket 保持私有，不破坏 skill 安全模型；图标小，代理读性能损耗可忽略；复用现有 `ObjectStore.Get`。
- **替代 A（presigned URL）**：拒绝。临时 URL 过期后头像 404，存 DB 不可靠。
- **替代 C（public bucket）**：拒绝。skill 内容同 bucket 不该公开；分离 bucket 又多一层。代理读最简。

### 决策 2：独立 bucket `pheromoneai-uploads`

- 与 `pheromoneai-skills` 隔离。skill 内容私有代理读、上传图公开代理读，职责分离，避免误配置导致 skill 内容暴露。
- 复用 `NewMinIOStore` 的 AutoCreate 逻辑，配置加 `uploads_bucket`。

### 决策 3：`GET /api/uploads/{key}` 公开不挂 JWT

- 头像要在登录页（未登录态）、分享页（无 JWT）展示，故读端点必须公开。
- 安全靠 key 不可猜测（RandomBase62，足够长度）+ 只存头像不存敏感数据。
- 写端点 `POST /api/uploads` 挂 JWT，只有登录用户能上传。

### 决策 4：key 格式 RandomBase62 + 原扩展名

- 如 `aB3xK9pQ.png`。RandomBase62 保证不可猜测，扩展名用于 `Content-Type` 推断。复用项目现有 `RandomBase62` 工具。

### 决策 5：avatar 校验放宽

- `ValidateAvatar` 允许 http(s) URL **或** `/api/uploads/` 开头相对路径。兼容现有 GitHub 头像 URL 与新上传路径。`AvatarMaxLen=512` 足够 `/api/uploads/{key}` 长度。

### 决策 6：updateTeam 409 修复

- `internal/team/handler/handler.go` 的 `updateTeam`（243-279）只调 `ValidateName` 后直接 `store.UpdateTeam`，未捕获 23505。补 `isUniqueViolation → ErrTeamNameTaken(409)`，与 `createTeam` 一致。

## Risks / Trade-offs

- [公开读端点被遍历] → key 用 RandomBase62 足够长度（≥10 字符），穷举不可行；只存头像非敏感数据。
- [上传滥用/大文件] → 限 image/* + ≤2MB + JWT 鉴权；后续可加 per-user 速率限制。
- [bucket 配置遗漏] → 复用 AutoCreate，dev 自动建；生产 fail-fast（ErrBucketMissing）。
- [代理读流量] → immutable 缓存头，浏览器/CDN 缓存后回源极少；图标小。

## Migration Plan

无数据库 migration。部署：配置加 `uploads_bucket` → 启动时 AutoCreate bucket → 上线 handler。回滚：删除路由，bucket 可保留（孤儿数据无影响）。

## Open Questions

无。
