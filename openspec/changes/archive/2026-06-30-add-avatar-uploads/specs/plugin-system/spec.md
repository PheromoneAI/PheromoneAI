## MODIFIED Requirements

### Requirement: ObjectStore 抽象与 S3/MinIO 适配

系统 SHALL 在 `internal/storage` 提供 `ObjectStore` 接口，使用 `minio-go/v7` 实现 S3 / MinIO 双适配，启动期校验 bucket 可用性。

系统 SHALL 支持独立的上传 bucket（`pheromoneai-uploads`）与 skill 内容 bucket（`pheromoneai-skills`）隔离，避免 skill 内容暴露风险。上传图走 `pheromoneai-uploads`，skill 内容继续走 `pheromoneai-skills`。

#### Scenario: 接口

- **GIVEN** `ObjectStore` 接口
- **THEN** SHALL 包含方法：
  - `Put(ctx, bucket, key, data, contentType) (storageURL, error)`
  - `Get(ctx, storageURL) ([]byte, error)`
  - `Delete(ctx, storageURL) error`

#### Scenario: 启动校验

- **WHEN** 进程启动连接对象存储
- **THEN** 校验配置的 bucket 存在
- **AND** 开发环境（`OBJECT_STORE_AUTO_CREATE=true`）自动创建
- **AND** 生产环境不存在则 `slog.Error` + 退出码 2

#### Scenario: 上传 bucket 独立配置

- **WHEN** `ObjectStoreConfig` 配置 `uploads_bucket`（默认 `pheromoneai-uploads`）
- **THEN** 系统 SHALL 在启动期校验/创建该 bucket（与 skills bucket 同样的 AutoCreate 逻辑）
- **AND** 头像上传 `POST /api/uploads` 写入 `uploads_bucket`
- **AND** skill 内容继续写入 skills bucket，两者隔离
