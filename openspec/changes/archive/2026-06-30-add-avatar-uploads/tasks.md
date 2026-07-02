# Implementation Tasks: add-avatar-uploads

## 1. 存储配置与 bucket 隔离

- [x] 1.1 `internal/config/config.go` 的 `ObjectStoreConfig` 加 `UploadsBucket string` 字段（mapstructure `uploads_bucket`）
- [x] 1.2 `configs/default.yaml` + `configs/production.yaml` 加 `uploads_bucket: pheromoneai-uploads`（`configs/development.yaml` 无 `object_store` 段，继承 default 默认值）
- [x] 1.3 `internal/storage` 启动校验/创建 uploads bucket（复用 NewMinIOStore AutoCreate 逻辑），与 skills bucket 隔离

## 2. 上传 handler

- [x] 2.1 新建 `internal/upload/handler.go`：`POST /api/uploads` 接收 multipart `file`，校验存在（缺则 400 `invalid_request`）
- [x] 2.2 校验 Content-Type 为 image/*（非则 415 `unsupported_media_type`）+ 大小 ≤2MB（超则 413 `file_too_large`）
- [x] 2.3 key = RandomBase62 + 原扩展名，调 `ObjectStore.Put(ctx, uploads_bucket, key, data, contentType)`
- [x] 2.4 返回 200 `{ "url": "/api/uploads/{key}" }`
- [x] 2.5 `GET /api/uploads/{key}` 公开端点：`ObjectStore.Get` 读 bytes，设 `Content-Type` + `Cache-Control: immutable, max-age=31536000`；key 不存在 404
- [x] 2.6 提供 `admin.MountUploads(s, g)`：POST 挂 JWT 组，GET 挂公开组，均在 admin 实例
- [x] 2.7 `cmd/admin/main.go` 调用 `MountUploads`
- [x] 2.8 集成测试：上传成功 / 非图片 415 / 超 2MB 413 / 无 file 400 / 读取成功+缓存头 / 读取 404 / 未认证 401（testcontainers MinIO）

## 3. PATCH /api/auth/me avatar

- [x] 3.1 `internal/auth/handler.go` 新增 `updateMeAvatar`（或扩展 updateMe 处理 avatar 字段），复用 userIDFromContext
- [x] 3.2 接收 `{ avatar? }`，校验为空/http(s) URL/`/api/uploads/` 开头（非则 400 `invalid_avatar_url`）
- [x] 3.3 写 `users.avatar_url`，返回更新后用户信息（复用 me() 响应结构）
- [x] 3.4 `MeRoute()` 注册 `PATCH /api/auth/me`（JWT 组）
- [x] 3.5 集成测试：更新头像 / 校验失败 400 / 未认证 401

## 4. avatar 校验放宽

- [x] 4.1 `internal/team/types.go` 的 `ValidateAvatar` 放宽：允许 http(s) URL 或 `/api/uploads/` 开头相对路径
- [x] 4.2 `internal/agent/types.go` 的 `ValidateAvatar` 同步放宽（复用同一规则）
- [x] 4.3 回归测试：Team/Agent 创建与更新接受 `/api/uploads/` 相对路径 avatar

## 5. updateTeam 重名 409 修复

- [x] 5.1 `internal/team/handler/handler.go` 的 `updateTeam`（243-279）补 `isUniqueViolation → ErrTeamNameTaken(409)` 转换，与 createTeam 一致
- [x] 5.2 集成测试：改名重名 409 / 改名为自身当前名正常

## 6. 验证

- [x] 6.1 `go build ./...` 通过
- [x] 6.2 `go test ./internal/upload/... ./internal/auth/... ./internal/team/... ./internal/agent/...` 通过
- [x] 6.3 `golangci-lint run` 改动包 0 issue
- [x] 6.4 `openspec validate add-avatar-uploads --strict` 通过
