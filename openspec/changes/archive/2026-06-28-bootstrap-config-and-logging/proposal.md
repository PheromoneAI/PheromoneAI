# Change: 配置加载与结构化日志

## Why

pheromoneai 是 Gateway + Worker 双进程架构，需要统一的配置加载入口和结构化日志基础设施。配置和日志是所有后续 proposal 的依赖——数据库连接、Redis、JWT 密钥、Agent 配置都通过配置中心管理；日志要支持 Loki 采集（结构化 JSON 输出）。

需在所有业务代码前确立：**单一配置入口、结构化日志、敏感字段不落地。**

## What Changes

- 新增能力 `config-and-logging`：配置加载 + 结构化日志
- 选用 **`spf13/viper` v1.20+** 做配置加载（YAML + env 覆盖 + 默认值）
- 选用 **Go 标准库 `log/slog`** 做日志（JSON Handler，输出 stdout）
- 配置文件分层：`configs/default.yaml`（默认值） → `configs/{env}.yaml` → env vars
- 敏感字段（密钥、API Key）SHALL NOT 从配置文件读取，仅从 env 或 K8s Secret 注入
- 启动期严格校验：配置缺失关键字段（DB / Redis / JWT 密钥）直接退出码 2
- 日志包含 trace context（`trace_id`、`span_id`），为后续 OTel 接入预留

## Impact

- 影响 spec：新增 `config-and-logging`
- 影响代码：
  - 新建 `internal/config/`（Loader、Schema 类型、校验逻辑）
  - 新建 `internal/logging/`（slog 初始化、context 工具）
  - 修改 `cmd/gateway/main.go`、`cmd/worker/main.go`：启动时加载配置 + 初始化 logger
  - 新建 `configs/default.yaml`、`configs/development.yaml`、`configs/production.yaml`
- 影响 spec project-skeleton：不变（仅在 internal/ 下新增包）

## Dependencies

- `bootstrap-go-monorepo`（必须先有 Go 工程结构）

## Non-goals

- 不接入 OpenTelemetry（仅预留 trace_id 字段，OTel SDK 在 monitoring proposal 引入）
- 不实现配置热加载（v0.1 重启生效即可，eino 框架推荐配置不变更）
- 不引入 Loki 客户端（slog 输出到 stdout，由 K8s 侧 Promtail 采集，详见运维 proposal）
