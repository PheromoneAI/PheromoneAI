# Tasks

## 1. 配置类型定义

- [x] 1.1 创建 `internal/config/config.go`，定义根配置结构 `Config`：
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
- [x] 1.2 每个子配置结构在自己的 proposal 引入时单独添加 mapstructure tag

## 2. Viper Loader

- [x] 2.1 创建 `internal/config/loader.go`，函数 `Load(component string, configPath string) (*Config, error)`：
  - 默认从 `./configs/default.yaml` 加载
  - 然后按 env (`PHEROMONEAI_ENV`) 加载 `configs/{env}.yaml`
  - 最后 env vars 覆盖（前缀 `PHEROMONEAI_`，下划线分隔，如 `PHEROMONEAI_DATABASE_HOST`）
  - `mapstructure` decode 到 `Config` 结构体
- [x] 2.2 处理 `--config <path>` CLI 参数，优先级最高（覆盖 env 变量）
- [x] 2.3 启动期严格校验函数 `Validate(cfg *Config) error`：
  - 关键字段非空：`app.name`、`app.env`、`logging.level`
  - 各子组件在引入时追加自己的校验

## 3. slog 日志初始化

- [x] 3.1 创建 `internal/logging/logging.go`：
```go
func Init(cfg LoggingConfig) error
func L() *slog.Logger                // 全局 logger
func WithContext(ctx context.Context, logger *slog.Logger) context.Context
func FromContext(ctx context.Context) *slog.Logger
```
- [x] 3.2 默认使用 `slog.NewJSONHandler(os.Stdout, ...)` 输出结构化 JSON
- [x] 3.3 自定义 `Handler` 包装：注入 `trace_id` / `span_id`（从 context 提取，预留 OTel hook）
- [x] 3.4 自定义敏感字段脱敏：日志属性 key 含 `password` / `secret` / `api_key` / `token` 时，value 显示为 `***redacted***`

## 4. 配置文件模板

- [x] 4.1 `configs/default.yaml`：所有字段的默认值
- [x] 4.2 `configs/development.yaml`：本地开发覆盖（log level=debug、DB 连本地）
- [x] 4.3 `configs/production.yaml`：生产覆盖（log level=info、连接池上限调高）
- [x] 4.4 创建 `configs/.env.example`：列出所有必需 env vars 及说明

## 5. 启动集成

- [x] 5.1 改造 `cmd/gateway/main.go`：
  - 解析 `--config` flag
  - 调 `config.Load("gateway", *configPath)`
  - 调 `config.Validate(cfg)` 失败 → exit code 2
  - 调 `logging.Init(cfg.Logging)`
  - 打印一行 startup log：版本 + env + git commit
- [x] 5.2 改造 `cmd/worker/main.go`：同上，component 改为 "worker"

## 6. 测试

- [x] 6.1 `internal/config/loader_test.go`：覆盖 default + env 覆盖 + CLI 优先级
- [x] 6.2 `internal/config/validate_test.go`：必填字段缺失校验失败
- [x] 6.3 `internal/logging/logging_test.go`：脱敏字段不出现在输出中
- [x] 6.4 mock 文件系统用 `testing/fstest` 或 viper 的 `SetFs`

## 7. 文档

- [x] 7.1 在 `docs/operations.md` 增加"配置说明"段，列出所有 env vars 和 YAML 字段
- [x] 7.2 README 增加"如何配置"段

---

## 实现说明（apply 时偏离 tasks.md 原文之处）

1. **4 binary 全部接入**（tasks.md 原文只提 gateway/worker）：骨架已演进为 4 binary（admin/gateway/worker/cronjobs），ARCHITECTURE.md 第 3 节明确 4 进程都用 config/logging。故 4 个 cmd main 全部经 `internal/bootstrap.Run` 接入，保持一致。cronjobs 保留 `-task` flag。

2. **`Validate(cfg, component)` 签名**：spec delta 要求 component 差异化校验（worker `Worker.Concurrency`、gateway/admin `HTTP.Port`），故 Validate 接收 component 参数。补了 `WorkerConfig`/`HTTPConfig` 占位结构（tasks.md 1.1 未列 Worker，由 spec delta 合理化扩展）。

3. **敏感字段机制完整但不强制**：spec delta "敏感字段来源约束" 要求 `secret_missing` 错误类型 + YAML 敏感扫描 WARN。机制已实现（`ErrSecretMissing` + `IsSecretMissing` + YAML 扫描 WARN），但当前 change 的 `Validate` 不强制 DB/JWT secret（留给后续 proposal 注册，符合 tasks.md 1.3"各子组件引入时追加校验"），避免无法启动。

4. **`logging.Init(Options)` 签名**：spec delta 要求固定字段 service/version，故 Init 接收 `Options{Service, Version, Level, Format, Output}` 而非裸 `LoggingConfig`。

5. **viper 升级 v1.20.1**：go.mod 原 viper v1.12（golangci-lint 传递依赖），升级到 v1.20.1（v1.20 线最新稳定 patch），转 direct 依赖。afero 用于测试的 MemMapFs。

6. **`.golangci.yml` 修正为合法 v2 schema**：原配置混入 v1 字段（`issues.exclude-dirs`/`exclude-rules`/`output.sort-results` 等），`config verify` 失败。重写为 v2 正确结构（`linters.exclusions.paths`/`rules`），排除规则对 `test/` 目录生效。

7. **脱敏关键词列表对齐 spec delta**：`password`/`secret`/`api_key`/`apikey`/`token`/`access_key`/`refresh_token`（含 `apikey`，spec delta 明确列出），子串匹配、不区分大小写，递归处理 `slog.Group`。config 的 YAML 扫描与 logging 的脱敏共用同一关键词集。

