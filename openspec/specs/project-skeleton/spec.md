# project-skeleton Specification

## Purpose
TBD - created by archiving change bootstrap-go-monorepo. Update Purpose after archive.
## Requirements
### Requirement: Go module 与版本

系统 SHALL 使用 Go 1.26 单 module 结构作为项目基底，module path 为 `github.com/PheromoneAI/pheromoneai`。

#### Scenario: go.mod 配置

- **WHEN** 仓库初始化
- **THEN** 根目录存在 `go.mod` 文件
- **AND** 首行 `module github.com/PheromoneAI/pheromoneai`
- **AND** `go 1.26` directive 存在
- **AND** `go mod verify` 通过

#### Scenario: 编译

- **WHEN** 运行 `go build ./cmd/...`
- **THEN** 不产生编译错误
- **AND** 在 `bin/admin`、`bin/gateway`、`bin/worker`、`bin/cronjobs` 生成可执行文件

### Requirement: 标准目录布局

系统 SHALL 按 golang-standards/project-layout 惯例组织目录，遵循 `cmd / internal / pkg / configs / migrations / scripts / test / docs` 划分。

#### Scenario: 目录存在性

- **WHEN** 仓库初始化完成
- **THEN** 以下目录存在：
  - `cmd/admin/`、`cmd/gateway/`、`cmd/worker/`、`cmd/cronjobs/`
  - `internal/`、`pkg/`
  - `configs/`、`migrations/`、`scripts/`、`test/`

#### Scenario: 编译器约束

- **WHEN** 任何外部 module 尝试 `import "github.com/PheromoneAI/pheromoneai/internal/..."`
- **THEN** Go 编译器 SHALL 拒绝（internal 包语义）
- **AND** 强制外部消费者只能用 `pkg/` 下的代码

### Requirement: Binary 入口与版本信息

系统 SHALL 为 admin / gateway / worker / cronjobs 各提供独立的 binary 入口，并通过 ldflags 注入版本号、commit hash、build time。四个 binary 共享 `internal/` 包，按职责切分进程：

| Binary | 职责 | 默认端口 | 发布节奏 |
|--------|------|---------|---------|
| `admin` | B 端后台 API（JWT 域）：Team / Agent / Skill / MCP / 凭证管理 / 评估 / 沙盒 / 管理 | 8080 | 高频（跟随 Web） |
| `gateway` | 外部入口（Bearer/HMAC 域）：`/api/v1/*`、`/a2a/*`、`/share/*`、`/api/v1/callbacks/mcp/*` | 8081 | 低频（稳定） |
| `worker` | eino 执行引擎，无业务 HTTP 入口，仅 `/health` + `/metrics` | 8090 | 中频 |
| `cronjobs` | K8s CronJob 触发的定时任务，按 `-task=<name>` 参数分发 | — | 任务级 |

> 详细路由归属见 `openspec/ARCHITECTURE.md`。

#### Scenario: 版本注入

- **WHEN** 运行 `go build -ldflags "-X main.version=v0.1.0"` 编译 `cmd/gateway`
- **THEN** 执行 `bin/gateway --version`
- **AND** 标准输出包含 `v0.1.0`
- **AND** 同时包含 commit 和 build time（若提供）

#### Scenario: 四 binary 一致版本

- **WHEN** 同次 `make build` 产出
- **THEN** `bin/admin`、`bin/gateway`、`bin/worker`、`bin/cronjobs` 四者打印相同 Version / Commit / BuildTime
- **AND** 这是单仓库单 release 的隐式约定

#### Scenario: 版本变量结构

- **GIVEN** `pkg/version/version.go`
- **THEN** 导出三个 string 变量：`Version`、`Commit`、`BuildTime`
- **AND** 默认值为 `dev`、`unknown`、`unknown`
- **AND** binary 入口通过 `-X` ldflags 覆盖

### Requirement: 构建工具链

系统 SHALL 通过 Makefile 提供标准化构建命令，覆盖编译、测试、静态检查、格式化、清理。

#### Scenario: 必备 Make targets

- **WHEN** 项目根目录运行 `make help`
- **THEN** 列出至少以下 targets：`build` / `test` / `lint` / `fmt` / `clean` / `tools`

#### Scenario: make build

- **WHEN** 运行 `make build`
- **THEN** 编译 `cmd/admin`、`cmd/gateway`、`cmd/worker`、`cmd/cronjobs` 四个 binary 到 `bin/`
- **AND** ldflags 自动注入 `Version`（取自 git tag 或环境变量 `VERSION`）、`Commit`（git rev-parse）、`BuildTime`（UTC 时间戳）

#### Scenario: make test

- **WHEN** 运行 `make test`
- **THEN** 执行 `go test ./... -race -coverprofile=coverage.out`
- **AND** 退出码 0 表示所有测试通过
- **AND** 生成 `coverage.out` 用于覆盖率分析

#### Scenario: make lint

- **WHEN** 运行 `make lint`
- **THEN** 调用本地 `bin/golangci-lint`（由 `make tools` 安装的固定版本）
- **AND** 退出码 0 表示无 lint 错误

#### Scenario: make fmt

- **WHEN** 运行 `make fmt`
- **THEN** 对所有 `.go` 文件依次执行 `gofmt -s -w` 和 `goimports -w`

### Requirement: 静态检查配置

系统 SHALL 配置 golangci-lint v1.63+ 启用业界主流 linter 集，提供严格但可执行的代码质量保障。

#### Scenario: 启用 linter 清单

- **GIVEN** `.golangci.yml`
- **THEN** 启用以下 linter：
  - 正确性：`errcheck`、`govet`、`staticcheck`、`bodyclose`、`noctx`、`nilerr`、`errorlint`
  - 简化：`gosimple`、`ineffassign`、`unused`
  - 安全：`gosec`
  - 代码风格：`revive`、`goimports`、`misspell`
  - 复杂度：`gocyclo`（阈值 15）

#### Scenario: 安全 linter 排除项

- **GIVEN** `gosec` 配置
- **THEN** SHALL 排除 SQL 模板文件路径 `migrations/**/*.sql`
- **AND** 排除明确的 false-positive 规则需在代码中用 `//#nosec G201` 注解并附理由

#### Scenario: lint 失败示例

- **WHEN** 提交一个未处理 error 返回值的代码
- **THEN** `make lint` 应失败，标记 `errcheck` 错误
- **AND** CI 将拒绝合并

### Requirement: 开发工具版本锁定

系统 SHALL 通过 `tools.go` 文件锁定开发工具版本，避免团队成员使用不同版本导致 lint 结果差异。

#### Scenario: tools.go 内容

- **GIVEN** `tools.go`（顶部 `//go:build tools` build tag 隔离）
- **THEN** 包含 underscore import：
  - `github.com/golangci/golangci-lint/cmd/golangci-lint`
  - `go.uber.org/mock/mockgen`
  - `golang.org/x/tools/cmd/goimports`
- **AND** 对应版本在 `go.mod` 中固定

#### Scenario: 安装工具

- **WHEN** 运行 `make tools`
- **THEN** 通过 `go install` 安装 `tools.go` 中所有 import 的工具到 `bin/` 或 GOPATH
- **AND** 安装版本与 `go.mod` 锁定一致

### Requirement: 仓库元数据文件

系统 SHALL 提供标准开源项目元数据文件。

#### Scenario: 根目录文件

- **WHEN** 仓库初始化完成
- **THEN** 根目录存在：
  - `README.md`：项目概述、构建命令、目录约定、链接到 `docs/` 设计文档
  - `CONTRIBUTING.md`：分支命名（feature/bugfix/hotfix）、commit message 规范（Conventional Commits）
  - `LICENSE`（v0.1 可为占位）
  - `.gitignore`：排除 `bin/`、`dist/`、`*.log`、`coverage.out`、`.env*`、IDE 文件
  - `.editorconfig`：UTF-8、LF、4-space tab（Go 文件用 tab）
  - `.gitattributes`：标记二进制文件、强制 LF

