# config-and-logging Specification

## Purpose
TBD - created by archiving change bootstrap-config-and-logging. Update Purpose after archive.
## Requirements
### Requirement: 配置加载流程

系统 SHALL 通过 `internal/config.Load(component, path)` 加载分层配置，按优先级依次合并：CLI `--config` > env vars (`PHEROMONEAI_*` 前缀) > `configs/{env}.yaml` > `configs/default.yaml`。

#### Scenario: 默认加载

- **WHEN** binary 启动未指定 `--config`，`PHEROMONEAI_ENV` 未设置
- **THEN** SHALL 加载 `./configs/default.yaml` 作为基底
- **AND** 校验通过后返回 `*Config` 结构体

#### Scenario: 按环境覆盖

- **WHEN** `PHEROMONEAI_ENV=production`
- **THEN** SHALL 先加载 `default.yaml`，再合并 `production.yaml`，后者覆盖前者
- **AND** YAML 文件不存在时返回错误，错误消息含期望路径

#### Scenario: env vars 覆盖

- **WHEN** 环境变量 `PHEROMONEAI_DATABASE_HOST=db.example.com` 已设
- **THEN** 合并 YAML 后 SHALL 将 `cfg.Database.Host = "db.example.com"`
- **AND** env var 名映射规则：每段下划线分隔，对应嵌套 YAML 字段

#### Scenario: CLI flag 最高优先级

- **WHEN** 启动命令 `gateway --config /etc/pheromoneai/gw.yaml`
- **THEN** SHALL 仅加载 `/etc/pheromoneai/gw.yaml`，忽略 env 路径推导
- **AND** env vars 仍可叠加覆盖

### Requirement: 配置校验

系统 SHALL 在启动期对加载后的配置做严格校验，关键字段缺失时进程退出码 2，避免裸跑。

#### Scenario: 必填字段缺失

- **WHEN** `cfg.App.Name` 为空字符串
- **THEN** `config.Validate(cfg)` 返回 error，error 消息含字段路径
- **AND** binary 入口检测到错误后 `os.Exit(2)`
- **AND** 不开放任何监听端口

#### Scenario: 按 component 差异化校验

- **WHEN** component=worker 启动
- **THEN** SHALL 额外要求 `Worker.Concurrency > 0`
- **WHEN** component=gateway 启动
- **THEN** SHALL 额外要求 `HTTP.Port > 0`

### Requirement: 敏感字段来源约束

系统 SHALL 禁止从 YAML 配置文件读取敏感凭证（DB 密码、加密主密钥、JWT secret、API Key），这些字段仅允许从 env vars 或 Secret Manager 注入。

#### Scenario: 敏感字段未配置

- **WHEN** `PHEROMONEAI_DATABASE_PASSWORD` env var 未设置
- **AND** YAML 中也没写 password
- **THEN** Validate 失败，错误码 `secret_missing`，提示从 env 注入

#### Scenario: YAML 中误写敏感字段告警

- **WHEN** YAML 文件中含 `database.password: "xxxx"` 明文
- **THEN** 加载流程 SHALL 写 WARN 日志：「检测到 YAML 中含敏感字段，请改用 env vars 注入」
- **AND** 但不阻止启动（兼容遗留场景，但记录可追溯）

### Requirement: slog 结构化日志

系统 SHALL 使用 Go 标准库 `log/slog` 输出 JSON 格式结构化日志到 stdout，含固定字段：`time`、`level`、`msg`、`service`、`version`。

#### Scenario: 日志格式

- **WHEN** 应用调用 `slog.Info("run started", "run_id", "abc", "agent_id", "xyz")`
- **THEN** stdout 输出一行 JSON：
```json
{"time":"2026-06-28T10:30:00.123Z","level":"INFO","msg":"run started","run_id":"abc","agent_id":"xyz","service":"pheromoneai-gateway","version":"v0.1.0"}
```
- **AND** 不输出多余空格 / 注释

#### Scenario: 日志级别过滤

- **WHEN** `cfg.Logging.Level="info"`
- **THEN** DEBUG 级别日志不输出
- **AND** INFO/WARN/ERROR 正常输出

#### Scenario: 不支持的格式

- **WHEN** `cfg.Logging.Format="xml"`
- **THEN** `logging.Init` 返回错误
- **AND** 仅支持 `json` 和 `text` 两种 format

### Requirement: 敏感字段日志脱敏

系统 SHALL 自动脱敏所有 key 名含敏感词的日志属性，值替换为 `***redacted***`。

#### Scenario: 脱敏触发

- **WHEN** 业务代码 `slog.Info("auth", "api_key", "sk-real-key")`
- **THEN** 输出中 `api_key` 字段值为 `"***redacted***"`
- **AND** 原始 key 名保留（便于追溯位置）

#### Scenario: 敏感词列表

- **GIVEN** 脱敏规则
- **THEN** 触发关键词（不区分大小写）：`password`、`secret`、`api_key`、`apikey`、`token`、`access_key`、`refresh_token`
- **AND** 关键词作为子串即可触发（如 `db_password`、`access_token` 也命中）

#### Scenario: 嵌套结构脱敏

- **WHEN** `slog.Info("config", slog.Group("auth", "jwt_secret", "xxx"))`
- **THEN** Group 内嵌字段也走相同脱敏规则

### Requirement: Context Logger

系统 SHALL 提供 context-scoped logger，业务代码通过 `logging.FromContext(ctx)` 获取当前请求/run 的 logger，自动携带 trace_id 等上下文。

#### Scenario: 注入

- **WHEN** Gateway 进入 HTTP handler，生成 trace_id="abc"
- **THEN** 调用 `ctx = logging.WithContext(ctx, logger.With("trace_id", "abc"))`
- **AND** 下游业务调用 `logging.FromContext(ctx).Info("...")` 输出自动含 trace_id

#### Scenario: 缺省回退

- **WHEN** 业务代码在没有注入 logger 的 context 上调用 `FromContext`
- **THEN** 返回全局 logger `logging.L()`
- **AND** 不 panic

### Requirement: 启动 banner

系统 SHALL 在每个 binary 启动后输出一行 INFO 日志，含：service 名、version、commit、env、PID，用于日志聚合时识别进程。

#### Scenario: 启动日志

- **WHEN** `cmd/gateway` 完成配置加载与 logger 初始化
- **THEN** 输出 INFO 日志：
```json
{"level":"INFO","msg":"starting","service":"pheromoneai-gateway","version":"v0.1.0","commit":"abc1234","env":"production","pid":12345}
```

### Requirement: 配置文件模板

系统 SHALL 提供至少 3 份配置模板：`default.yaml`、`development.yaml`、`production.yaml`，覆盖典型场景。

#### Scenario: 模板存在性

- **WHEN** 仓库初始化
- **THEN** `configs/` 目录下存在以下文件：
  - `default.yaml`：所有字段的安全默认值（不含密钥）
  - `development.yaml`：本地开发覆盖（debug log、本地 DB / Redis）
  - `production.yaml`：生产覆盖（info log、调高连接池上限）
  - `.env.example`：所有必需 env vars 的注释文档

#### Scenario: default.yaml 不含敏感字段

- **WHEN** 检查 `default.yaml` 内容
- **THEN** SHALL NOT 含 `password`、`api_key`、`secret` 等明文值
- **AND** 仅含基础设施级配置（host、port、连接池、超时等）

