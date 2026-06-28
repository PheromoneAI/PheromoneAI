# Tasks

## 1. 配置类型定义

- [ ] 1.1 创建 `internal/config/config.go`，定义根配置结构 `Config`：
```go
type Config struct {
    App        AppConfig
    HTTP       HTTPConfig         // 由 bootstrap-http-server 扩展
    Database   DatabaseConfig     // 由 bootstrap-postgres-and-redis 扩展
    Redis      RedisConfig        // 同上
    Logging    LoggingConfig
    JWT        JWTConfig          // 占位，crypto-jwt proposal 填充
}

type AppConfig struct {
    Name      string `mapstructure:"name"`
    Env       string `mapstructure:"env"`          // dev / staging / prod
    Component string `mapstructure:"component"`    // gateway / worker
}

type LoggingConfig struct {
    Level  string `mapstructure:"level"`  // debug / info / warn / error
    Format string `mapstructure:"format"` // json / text
    Output string `mapstructure:"output"` // stdout / file:/path
}
```
- [ ] 1.2 每个子配置结构在自己的 proposal 引入时单独添加 mapstructure tag

## 2. Viper Loader

- [ ] 2.1 创建 `internal/config/loader.go`，函数 `Load(component string, configPath string) (*Config, error)`：
  - 默认从 `./configs/default.yaml` 加载
  - 然后按 env (`AGENTMESH_ENV`) 加载 `configs/{env}.yaml`
  - 最后 env vars 覆盖（前缀 `AGENTMESH_`，下划线分隔，如 `AGENTMESH_DATABASE_HOST`）
  - `mapstructure` decode 到 `Config` 结构体
- [ ] 2.2 处理 `--config <path>` CLI 参数，优先级最高（覆盖 env 变量）
- [ ] 2.3 启动期严格校验函数 `Validate(cfg *Config) error`：
  - 关键字段非空：`app.name`、`app.env`、`logging.level`
  - 各子组件在引入时追加自己的校验

## 3. slog 日志初始化

- [ ] 3.1 创建 `internal/logging/logging.go`：
```go
func Init(cfg LoggingConfig) error
func L() *slog.Logger                // 全局 logger
func WithContext(ctx context.Context, logger *slog.Logger) context.Context
func FromContext(ctx context.Context) *slog.Logger
```
- [ ] 3.2 默认使用 `slog.NewJSONHandler(os.Stdout, ...)` 输出结构化 JSON
- [ ] 3.3 自定义 `Handler` 包装：注入 `trace_id` / `span_id`（从 context 提取，预留 OTel hook）
- [ ] 3.4 自定义敏感字段脱敏：日志属性 key 含 `password` / `secret` / `api_key` / `token` 时，value 显示为 `***redacted***`

## 4. 配置文件模板

- [ ] 4.1 `configs/default.yaml`：所有字段的默认值
- [ ] 4.2 `configs/development.yaml`：本地开发覆盖（log level=debug、DB 连本地）
- [ ] 4.3 `configs/production.yaml`：生产覆盖（log level=info、连接池上限调高）
- [ ] 4.4 创建 `configs/.env.example`：列出所有必需 env vars 及说明

## 5. 启动集成

- [ ] 5.1 改造 `cmd/gateway/main.go`：
  - 解析 `--config` flag
  - 调 `config.Load("gateway", *configPath)`
  - 调 `config.Validate(cfg)` 失败 → exit code 2
  - 调 `logging.Init(cfg.Logging)`
  - 打印一行 startup log：版本 + env + git commit
- [ ] 5.2 改造 `cmd/worker/main.go`：同上，component 改为 "worker"

## 6. 测试

- [ ] 6.1 `internal/config/loader_test.go`：覆盖 default + env 覆盖 + CLI 优先级
- [ ] 6.2 `internal/config/validate_test.go`：必填字段缺失校验失败
- [ ] 6.3 `internal/logging/logging_test.go`：脱敏字段不出现在输出中
- [ ] 6.4 mock 文件系统用 `testing/fstest` 或 viper 的 `SetFs`

## 7. 文档

- [ ] 7.1 在 `docs/operations.md` 增加"配置说明"段，列出所有 env vars 和 YAML 字段
- [ ] 7.2 README 增加"如何配置"段
