# Change: 初始化 Go 单仓库工程骨架

## Why

pheromoneai 是新建项目，需要先固化 Go 工程目录结构、构建工具链和静态检查工具。骨架建好之后，后续所有 proposal 在标准位置加代码，避免边写边搬目录。

## What Changes

- 新增能力 `project-skeleton`：Go 单仓库 + cmd/internal/pkg 目录布局 + Makefile + 标准化静态检查
- 选用 Go **1.26**（2026-02 发布的最新稳定版本，Green Tea GC 默认启用、`new(expr)` 语法糖、generic 自引用支持、`go fix` 现代化器）
- 包管理用 `go.mod`，依赖锁通过 `go.sum`
- 静态检查 `golangci-lint v1.63+` + `gofmt -s` + `goimports` + `staticcheck` + `gosec`（安全扫描）
- 测试 `go test` + `testify` + `gomock`（mock 生成）
- 包含**四个**最小化 binary 入口，目前仅打印 banner 退出，让 CI 能编译：
  - `cmd/admin` — B 端后台 API（JWT 域，跟随 Web 频繁发布）
  - `cmd/gateway` — 外部 API + A2A + 分享（Bearer/HMAC 域，稳定缓慢发布）
  - `cmd/worker` — eino 执行引擎（无 HTTP 业务入口，仅 /health + /metrics）
  - `cmd/cronjobs` — K8s CronJob 触发的定时任务（agent_purge / heartbeat_timeout 等）

> **拆分理由**：admin（运营操作，周级迭代）与 gateway（对外集成，稳定）不应共享发布节奏。Web 后台改一行文案触发滚动重启，不应让外部 Bearer 客户端和 SSE 连接受影响。详细路由归属表见 `openspec/ARCHITECTURE.md`。

## Impact

- 影响 spec：新增 `project-skeleton`
- 影响代码：
  - 新建 `go.mod`、`Makefile`、`.golangci.yml`、`.editorconfig`、`.gitignore`
  - 新建目录 `cmd/`、`internal/`、`pkg/`、`configs/`、`migrations/`、`scripts/`、`test/`
  - 新建占位文件 `cmd/admin/main.go`、`cmd/gateway/main.go`、`cmd/worker/main.go`、`cmd/cronjobs/main.go`
  - `tools.go` 锁定开发工具版本（gomock、golangci-lint 等）
- 影响外部：无

## Dependencies

无（这是 0 号依赖）

## Non-goals

- 不写业务逻辑（仅骨架）
- 不写 HTTP 路由 / 数据库连接（后续 proposal）
- 不引入 web/ 前端目录（由 `bootstrap-web-skeleton` 负责）
