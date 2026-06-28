# Design Decisions

## Go 版本选择

**选 Go 1.26**（2026-02-10 发布的最新稳定版本）：
- **Green Tea GC 默认启用**：1.25 的实验 GC 在 1.26 转正，分配密集型工作负载延迟可降 3-5%
- **`new(expr)` 语法糖**：可用 `new(yearsSince(born))` 一行初始化指针变量（对 JSON 可选字段、protobuf 等友好）
- **generic 自引用**：`type Adder[A Adder[A]] interface{...}` 支持，对实现复杂泛型数据结构有利
- **`go fix` 现代化器**：自动升级老代码到最新语言/库 API
- **cgo 开销下降 30%**：将来需调 pgvector C 扩展或本地 LLM 推理库时受益
- eino 框架要求 `1.21+`，1.26 兼容

## 目录布局：标准 `cmd/internal/pkg`

按 [golang-standards/project-layout](https://github.com/golang-standards/project-layout) 社区惯例：

```
agentmesh/
├── cmd/
│   ├── gateway/    # Gateway binary 入口
│   └── worker/     # Worker binary 入口
├── internal/       # 不对外暴露的实现（编译器强制）
│   ├── gateway/    # Gateway 层
│   ├── worker/     # Worker 层
│   ├── store/      # 数据访问
│   ├── auth/       # OIDC + JWT
│   ├── model/      # LLM Provider
│   ├── eval/       # 评估引擎
│   ├── memory/     # 记忆系统
│   ├── a2a/        # A2A 协议
│   ├── streambridge/
│   └── plugin/
├── pkg/            # 可被外部 import 的工具（如 client SDK，留 v0.2 用）
│   └── version/
├── configs/        # 部署配置模板（YAML）
├── migrations/     # SQL 迁移脚本
├── scripts/        # 运维脚本
├── test/           # 集成测试（按 go test 惯例放 *_test.go 在包内，本目录放 fixtures）
├── docs/           # 设计文档（已存在）
├── openspec/       # spec-driven 工作流（已存在）
└── web/            # React 前端（独立子目录，由 bootstrap-web-skeleton 创建）
```

**理由：**
- `internal/` 阻止外部 import，避免被当库消费时暴露实现
- `pkg/` 仅放对外契约（v0.2 想做 Go SDK 时再扩展）
- `cmd/` 下每个子目录对应一个 binary，便于 `go build ./cmd/gateway`

## Module path 选择

`github.com/agentmesh/agentmesh`，理由：
- 短，社区习惯
- 对应可能的开源/镜像仓库路径

**注意**：目前项目实际路径在 `g.hz.netease.com/grap/119agent/agentmesh`，但 Go module path 不必等于 git 路径，社区主流是按 GitHub-style 命名（即使不开源），方便后续迁移。

## golangci-lint v1.63 vs v2.x

> **apply 阶段修订（2026-06-28）**：原选 v1.63.4，但 v1.x 全系列已不可安装——其传递依赖 `github.com/tdakkota/asciicheck` 仓库被作者删除（所有版本 404）。v2.12.2 改用 golangci 自己 fork 的 `github.com/golangci/asciicheck`，是当前最低可安装的稳定线。故实际选用 **v2.12.2**。

选 **v2.12.2**（原计划 v1.63.4，因上游依赖腐烂升级）：

v2 与 v1 的配置差异（已在 `.golangci.yml` 适配）：
- 顶层需 `version: "2"`
- `gosimple` 被吸收进 `staticcheck`（staticcheck 默认运行简化检查）
- `goimports` 从 linters 移到独立的 `formatters` 区
- `linters-settings` → `linters.settings`
- `output.formats` 从列表改为 map

spec 要求的 15 个 linter 在 v2 中全部覆盖（gosimple 经 staticcheck，goimports 经 formatters）。


## 工具版本锁定方式：`tools.go`

```go
//go:build tools
// +build tools

package tools

import (
    _ "github.com/golangci/golangci-lint/cmd/golangci-lint"
    _ "go.uber.org/mock/mockgen"
    _ "golang.org/x/tools/cmd/goimports"
)
```

理由：
- 利用 `go.mod` 自身锁版本，无额外文件
- `make tools` 走 `go install` 自动按 mod 版本安装
- 比手动写 `tools/Makefile` 更标准

## Makefile vs Taskfile / Just

选 **Makefile**：Go 项目标配，团队熟悉度最高；目标简单（build/test/lint），不需要 Taskfile 那种动态变量。

## 模块化拆分时机

不在本 proposal 拆 Go workspace（`go.work`）多模块。理由：
- 单仓单 module 适合 monorepo 一体化部署
- 拆 module 增加版本协调成本，eino 本身就是单 module
- 后续如需开放 SDK，再独立 `pkg/client` 为 submodule

## 版本号注入

通过 ldflags：
```
go build -ldflags "-X 'main.version=v0.1.0' -X 'main.commit=$(git rev-parse HEAD)' -X 'main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)'"
```

不依赖 git tag 自动推断（CI 显式传入更可控）。

## 暂不引入的工具

| 工具 | 暂不引入原因 |
|------|-------------|
| `go-task/task` | Makefile 已够用 |
| `air` 热重载 | 后续单独 proposal 接入 dev experience |
| `dlv` 调试器 | 开发者本地装即可，不入 tools.go |
| `protoc` | v0.1 不用 protobuf |
