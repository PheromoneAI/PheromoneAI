# Contributing to PheromoneAI

感谢参与 PheromoneAI 开发！本指南约定分支命名、commit message 与 PR 流程。

## 开发环境

- Go 1.26+
- Make
- 首次拉取代码后运行 `make tools` 安装固定版本的开发工具（golangci-lint / mockgen / goimports）

## 分支命名

从 `main` 切出，按变更类型加前缀：

| 前缀 | 用途 | 示例 |
|------|------|------|
| `feature/` | 新功能 | `feature/add-agent-crud` |
| `bugfix/` | 缺陷修复 | `bugfix/fix-sse-reconnect` |
| `hotfix/` | 紧急线上修复 | `hotfix/gateway-auth-leak` |
| `chore/` | 构建 / 依赖 / 文档 | `chore/upgrade-golangci` |

## Commit Message 规范

遵循 [Conventional Commits](https://www.conventionalcommits.org/)：

```
<type>(<scope>): <subject>

<body 可选>

<footer 可选>
```

- **type**：`feat` / `fix` / `chore` / `docs` / `refactor` / `test` / `build` / `ci` / `perf`
- **scope**：受影响的进程或模块，如 `admin` / `gateway` / `worker` / `cronjobs` / `schema` / `web`
- **subject**：祈使句、中文或英文均可，不加句号

示例：

```
feat(admin): 添加 Team CRUD 与成员管理
fix(gateway): 修复 SSE 重连时 Last-Event-ID 解析错误
chore(build): 升级 golangci-lint 至 v1.63.4
docs(arch): 补充路由归属总表
```

## PR 流程

1. 确保本地通过 `make verify`（build + lint + test）
2. PR 标题与首条 commit 一致，遵循 Conventional Commits
3. PR 描述说明：变更动机、影响范围、验证方式
4. 至少一名 reviewer approve 后合并，默认 squash merge

## spec-driven 工作流

本项目用 [OpenSpec](openspec/) 管理变更提案。新增功能前先创建 change proposal：

```bash
openspec list                          # 查看现有 change
openspec validate <id> --type change --strict   # 校验
openspec archive <id>                  # 实现完成后归档
```

实现一个 change 的标准流程见 [`openspec/HANDOFF.md`](openspec/HANDOFF.md)。

## 代码风格

- Go：`gofmt -s` + `goimports`，本地前缀 `github.com/PheromoneAI/pheromoneai`
- 默认不写注释，仅在 WHY 非显然时加（隐藏约束、workaround）
- 公开 API（HTTP handler、跨包接口）写 godoc
- 日志用 `slog` 结构化字段，禁止 `fmt.Printf` 进主分支
