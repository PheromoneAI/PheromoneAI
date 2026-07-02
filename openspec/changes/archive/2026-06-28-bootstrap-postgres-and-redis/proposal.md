# Change: PostgreSQL 与 Redis 客户端基础设施

## Why

pheromoneai 强依赖 PostgreSQL（任务队列 + 业务表 + pgvector + Checkpoint）和 Redis（StreamBridge + 记忆队列 + 限流计数 + 取消信号）。所有数据访问 proposal 都依赖统一的客户端池、迁移工具、健康检查。需要在加业务表之前先确立数据库工具链。

## What Changes

- 新增能力 `data-stores`：PG / Redis 连接池 + 迁移工具 + 健康检查 + 通用 store 接口约定
- 选用 **`jackc/pgx/v5`** 作为 PG 驱动（高性能、社区主流、支持 pgvector）
- 不使用 ORM（保持 SQL 透明，便于 Advisory Lock、Stream、JSONB 等高级特性），用 **`sqlc v1.27+`** 生成类型安全查询代码
- 选用 **`golang-migrate/migrate v4.18+`** 做迁移（CLI + Go 库双形态）
- 选用 **`redis/go-redis/v9`** 作为 Redis 客户端（v9 是当前主线，支持 Cluster / Sentinel / Streams / Pub-Sub）
- 提供 `Ping()` 健康检查供 K8s probe 和后续 monitoring 使用
- 提供 `internal/store/pg/` 和 `internal/store/redis/` 两个客户端包，封装连接池配置（超时、最大连接、重试）
- 启动时验证可达性，pgvector 扩展存在性检查

## Impact

- 影响 spec：新增 `data-stores`
- 影响代码：
  - 新建 `internal/store/pg/`：`Client`、`Open(ctx, cfg) (*Client, error)`、`Ping(ctx) error`、`Close()`
  - 新建 `internal/store/redis/`：`Client`、`Open / Ping / Close`
  - 新建 `migrations/`：放置 `golang-migrate` 格式的 `.up.sql` / `.down.sql` 文件
  - 新建 `Makefile` targets：`migrate-up` / `migrate-down` / `migrate-create`
  - 新建 `sqlc.yaml` 配置（仅占位，业务查询由后续 proposal 添加）
  - 修改 `internal/config/config.go`：扩展 `DatabaseConfig`、`RedisConfig`
  - 修改 `cmd/gateway/main.go` 和 `cmd/worker/main.go`：启动时连接 + 关闭时 graceful shutdown

## Dependencies

- `bootstrap-go-monorepo`
- `bootstrap-config-and-logging`

## Non-goals

- 不引入业务表 schema（由后续 schema proposal 系列负责）
- 不引入 pgvector 业务用法（仅校验扩展存在）
- 不实现 Redis Cluster 客户端封装（v0.1 用单点或主从，go-redis 内置支持，不需要自封）
- 不集成 sentry / OTel hooks（运维 proposal 处理）
