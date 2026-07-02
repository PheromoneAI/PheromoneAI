# Tasks

## 1. Go 工程初始化

- [x] 1.1 创建 `go.mod`，module path `github.com/PheromoneAI/pheromoneai`，go directive `1.26`
- [x] 1.2 创建 `.gitignore`（排除 `bin/`、`dist/`、`*.log`、`coverage.out`、`.env`、IDE 文件）
- [x] 1.3 创建 `.editorconfig`（统一缩进 / LF 行尾 / UTF-8）
- [x] 1.4 创建标准目录结构：`cmd/admin`、`cmd/gateway`、`cmd/worker`、`cmd/cronjobs`、`internal/`、`pkg/`、`configs/`、`migrations/`、`scripts/`、`test/`、`docs/`

## 2. 最小可编译入口

- [x] 2.1 `cmd/admin/main.go`：打印 `pheromoneai-admin version <ver>` 后退出
- [x] 2.2 `cmd/gateway/main.go`：打印 `pheromoneai-gateway version <ver>` 后退出
- [x] 2.3 `cmd/worker/main.go`：打印 `pheromoneai-worker version <ver>` 后退出
- [x] 2.4 `cmd/cronjobs/main.go`：打印 `pheromoneai-cronjobs version <ver>` 后退出（接受 `-task=<name>` 参数占位）
- [x] 2.5 使用 `-ldflags "-X main.version=..."` 注入版本号
- [x] 2.6 `pkg/version/version.go`：导出 `Version`、`Commit`、`BuildTime` 三个变量

## 3. 构建工具链

- [x] 3.1 创建 `Makefile`，包含 targets：
  - `build`：编译四个 binary 到 `bin/`（admin / gateway / worker / cronjobs）
  - `test`：`go test ./... -race -coverprofile=coverage.out`
  - `lint`：执行 `golangci-lint run`
  - `fmt`：`gofmt -s -w` + `goimports -w`
  - `clean`：删除 `bin/`、`coverage.out`
  - `tools`：通过 `tools.go` 安装开发工具
- [x] 3.2 `tools.go` 锁定工具版本（用 `//go:build tools` tag 隔离）：
  - `github.com/golangci/golangci-lint/cmd/golangci-lint v1.63.4`
  - `go.uber.org/mock/mockgen v0.5.0`
  - `golang.org/x/tools/cmd/goimports`

## 4. 静态检查与代码质量

- [x] 4.1 创建 `.golangci.yml`，启用：`errcheck` `gosimple` `govet` `ineffassign` `staticcheck` `unused` `gosec` `revive` `goimports` `gocyclo`（阈值 15）`misspell` `bodyclose` `noctx` `nilerr` `errorlint`
- [x] 4.2 配置 `gosec` 排除 `internal/store/migrations/*`（SQL 文件 false positive）
- [x] 4.3 创建 `.gitattributes`（标记二进制文件、统一 LF）

## 5. 文档

- [x] 5.1 新增 `README.md` 项目根说明：架构图链接、构建命令、目录约定
- [x] 5.2 新增 `CONTRIBUTING.md`：分支命名、commit message、PR 流程
- [x] 5.3 新增 `LICENSE`（占位，待法务确认）

## 6. 验证

- [x] 6.1 `make build` 产出 `bin/admin`、`bin/gateway`、`bin/worker`、`bin/cronjobs`
- [x] 6.2 `bin/gateway --version` 打印版本号（其他三个同样支持）
- [x] 6.3 `make lint` 通过（0 errors）
- [x] 6.4 `make test` 通过（暂无测试文件也应返回 0）
