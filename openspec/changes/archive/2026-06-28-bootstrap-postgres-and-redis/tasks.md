# Tasks

## 1. PostgreSQL 客户端

- [x] 1.1 `go get github.com/jackc/pgx/v5` 和 `github.com/jackc/pgx/v5/pgxpool`
- [x] 1.2 `go get github.com/pgvector/pgvector-go`（pgvector 类型支持，业务用）
- [x] 1.3 创建 `internal/store/pg/client.go`：
```go
type Client struct {
    Pool *pgxpool.Pool
    cfg  Config
}

func Open(ctx context.Context, cfg Config) (*Client, error)
func (c *Client) Ping(ctx context.Context) error
func (c *Client) Close()
```
- [x] 1.4 连接池配置：`MaxConns`（默认 25）、`MinConns`（默认 2）、`MaxConnLifetime`（默认 1h）、`MaxConnIdleTime`（默认 30min）、`HealthCheckPeriod`（默认 1min），通过 `DatabaseConfig` 暴露
- [x] 1.5 启动期 `Open` 内部执行 `Ping` 验证可达；执行 `SELECT extname FROM pg_extension WHERE extname='vector'` 校验 pgvector 已安装

## 2. Redis 客户端

- [x] 2.1 `go get github.com/redis/go-redis/v9`
- [x] 2.2 创建 `internal/store/redis/client.go`：
```go
type Client struct {
    *redis.Client
    cfg Config
}

func Open(ctx context.Context, cfg Config) (*Client, error)
func (c *Client) Ping(ctx context.Context) error
func (c *Client) Close() error
```
- [x] 2.3 支持单点 URL（`redis://host:port/db`）和带 TLS / AUTH 的 URL（go-redis 自动解析）
- [x] 2.4 连接池：`PoolSize`（默认 10*CPU）、`MinIdleConns`（默认 2）、`DialTimeout`（默认 5s）、`ReadTimeout` / `WriteTimeout`（默认 3s）

## 3. 迁移工具链

- [x] 3.1 `go get -tool github.com/golang-migrate/migrate/v4/cmd/migrate@v4.18`（用 tools.go 锁版本）
- [x] 3.2 创建 `migrations/` 目录，约定文件命名 `{NNNN}_{description}.up.sql` / `{NNNN}_{description}.down.sql`
- [x] 3.3 创建 `migrations/0001_init.up.sql` 和 `0001_init.down.sql` 作为占位 / 启用扩展：
```sql
-- 0001_init.up.sql
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
```
- [x] 3.4 创建 Makefile targets：
  - `migrate-up`：`migrate -path migrations -database "$DATABASE_URL" up`
  - `migrate-down`：`migrate ... down 1`
  - `migrate-create name=xxx`：`migrate create -ext sql -dir migrations -seq xxx`
  - `migrate-version`：查看当前版本
- [x] 3.5 集成测试 helper `test/dbtest/`：用 testcontainers-go 启动临时 PG + 自动跑迁移

## 4. SQL 代码生成（sqlc 准备）

- [x] 4.1 创建 `sqlc.yaml`，配置：
  - engine: postgresql
  - schema: `migrations/`
  - queries: `internal/store/pg/queries/` (空目录占位)
  - generated code: `internal/store/pg/gen/`
- [x] 4.2 `tools.go` 加入 `github.com/sqlc-dev/sqlc/cmd/sqlc v1.27+`
- [x] 4.3 Makefile 加 `sqlc-generate` target

## 5. 配置 schema 扩展

- [x] 5.1 `internal/config/config.go` 加入：
```go
type DatabaseConfig struct {
    Host              string        `mapstructure:"host"`
    Port              int           `mapstructure:"port"`
    Name              string        `mapstructure:"name"`
    User              string        `mapstructure:"user"`
    Password          string        `mapstructure:"password"` // 仅 env 注入
    SSLMode           string        `mapstructure:"sslmode"`  // disable / require / verify-full
    MaxConns          int32         `mapstructure:"max_conns"`
    MinConns          int32         `mapstructure:"min_conns"`
    MaxConnLifetime   time.Duration `mapstructure:"max_conn_lifetime"`
    MaxConnIdleTime   time.Duration `mapstructure:"max_conn_idle_time"`
    HealthCheckPeriod time.Duration `mapstructure:"health_check_period"`
    StatementTimeout  time.Duration `mapstructure:"statement_timeout"`
}

type RedisConfig struct {
    URL          string        `mapstructure:"url"`
    PoolSize     int           `mapstructure:"pool_size"`
    MinIdleConns int           `mapstructure:"min_idle_conns"`
    DialTimeout  time.Duration `mapstructure:"dial_timeout"`
    ReadTimeout  time.Duration `mapstructure:"read_timeout"`
    WriteTimeout time.Duration `mapstructure:"write_timeout"`
}
```
- [x] 5.2 `Validate` 中加入校验：DB 必填 `Host/Name/User`、Redis 必填 `URL`
- [x] 5.3 `configs/default.yaml` 加入合理默认值

## 6. 启动集成 + 优雅退出

- [x] 6.1 `cmd/gateway/main.go` 启动后：
  - 调 `pg.Open(ctx, cfg.Database)` 获得 PG client
  - 调 `redisstore.Open(ctx, cfg.Redis)` 获得 Redis client
  - 任一失败 → log error 后 `os.Exit(1)`
  - 注册 SIGTERM / SIGINT handler，进程退出时调 `Close()` 释放资源
- [x] 6.2 worker 同样集成

## 7. 测试

- [x] 7.1 `internal/store/pg/client_test.go` + `redis/client_test.go`：用 testcontainers 启动 ephemeral PG/Redis 跑 Ping
- [x] 7.2 `migrations/0001_init` 双向（up + down）的回归测试
- [x] 7.3 配置校验单测：缺字段 / 不合法 URL

## 8. 文档

- [x] 8.1 `docs/operations.md` 增加"数据库与迁移"段：列出 migrate 命令、配置项、最小权限要求
- [x] 8.2 README 增加"本地起 PG/Redis"段，附 docker-compose.yml 示例
