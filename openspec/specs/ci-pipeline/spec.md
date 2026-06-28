# ci-pipeline Specification

## Purpose
TBD - created by archiving change bootstrap-ci-pipeline. Update Purpose after archive.
## Requirements
### Requirement: CI workflow 触发条件

系统 SHALL 在 `.github/workflows/ci.yml` 定义 CI 流水线，触发条件覆盖 PR 和 main push，并配置并发取消防止重复运行。

#### Scenario: 触发条件

- **GIVEN** `.github/workflows/ci.yml`
- **THEN** 触发器至少含：
  - `pull_request`（任意分支提 PR）
  - `push: { branches: [main] }`

#### Scenario: 并发取消

- **GIVEN** workflow 顶层
- **THEN** 含 concurrency block：
```yaml
concurrency:
  group: ${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true
```
- **AND** 同分支新 push 会取消旧的运行

### Requirement: Go 质量检查 job

系统 SHALL 通过 `go-quality` job 在 CI 中执行 go mod download + golangci-lint + go test 全套质量检查。

#### Scenario: 步骤序列

- **GIVEN** go-quality job
- **THEN** 步骤至少含：
  - `actions/checkout@v4`
  - `actions/setup-go@v5` 带 `go-version: ${{ env.GO_VERSION }}` 和 `cache: true`
  - `go mod download`
  - `make lint`（含 golangci-lint）
  - `make test`（含 `-race -coverprofile=coverage.out`）
  - `actions/upload-artifact@v4` 上传 coverage.out

#### Scenario: lint 失败阻塞

- **WHEN** golangci-lint 报错
- **THEN** job 失败
- **AND** PR 状态变红，禁止合并

#### Scenario: 测试失败阻塞

- **WHEN** 任一 go test 失败
- **THEN** job 失败
- **AND** -race flag 检测到 data race 也算失败

### Requirement: Go 安全扫描 job

系统 SHALL 通过 `go-security` job 运行 `gosec` 和 `govulncheck`，将结果以 SARIF 格式上传到 GitHub Security tab。

#### Scenario: gosec 扫描

- **GIVEN** go-security job
- **THEN** 步骤含 `gosec -fmt=sarif -out=gosec.sarif ./...`
- **AND** 用 `github/codeql-action/upload-sarif@v3` 上传结果

#### Scenario: govulncheck 扫描

- **WHEN** 步骤运行 `govulncheck ./...`
- **THEN** 检测代码中实际调用的依赖漏洞（不是所有依赖）
- **AND** 发现 HIGH/CRITICAL 漏洞时 job 失败

### Requirement: Web 质量检查 job

系统 SHALL 通过 `web-quality` job 在 CI 中执行 pnpm install + typecheck + lint + build，验证前端工程完整可构建。

#### Scenario: pnpm setup

- **GIVEN** web-quality job
- **THEN** 步骤含：
  - `actions/checkout@v4`
  - `pnpm/action-setup@v4` 带 `version: 9`
  - `actions/setup-node@v4` 带 `node-version: 20`、`cache: 'pnpm'`、`cache-dependency-path: 'web/pnpm-lock.yaml'`
  - `cd web && pnpm install --frozen-lockfile`

#### Scenario: 质量检查序列

- **WHEN** 依赖安装完毕
- **THEN** 依次运行：
  - `pnpm typecheck`
  - `pnpm lint`
  - `pnpm build`
- **AND** 任一失败 job 失败

### Requirement: 迁移可逆性测试 job

系统 SHALL 通过 `migration-test` job 启动 ephemeral PostgreSQL 容器，验证迁移 up + down 均成功，schema 与 baseline 一致。

#### Scenario: PG 服务容器

- **GIVEN** migration-test job
- **THEN** services 配置 `postgres:16-alpine` 或同等 pgvector-enabled 镜像
- **AND** healthcheck 通过后 job 步骤继续

#### Scenario: 迁移序列

- **WHEN** migrate CLI 已安装
- **THEN** 依次运行：
  - `migrate -path migrations -database $DATABASE_URL up`
  - 校验 final schema（pg_dump --schema-only 与 baseline 对比，可允许格式差异但表/列/索引一致）
  - `migrate -path migrations -database $DATABASE_URL down`（全量回滚）
  - 校验空 schema

#### Scenario: 失败容忍策略

- **WHEN** migration-test 失败
- **THEN** PR 状态显示失败但 SHALL NOT 阻塞合并（仅警告）
- **AND** main 分支 push 时同样跑，团队收到通知

### Requirement: 集成测试 job

系统 SHALL 在 main 分支 push 时运行 integration-test job，启动 PG + Redis 服务容器执行 build tag `integration` 的测试。

#### Scenario: 触发条件

- **WHEN** push 到 main 或打 tag
- **THEN** integration-test job 触发
- **AND** PR 不触发（节省 CI 时间）

#### Scenario: 测试命令

- **WHEN** job 运行
- **THEN** 执行 `go test -tags=integration -timeout=15m ./test/...`
- **AND** 服务容器：postgres + redis

### Requirement: 容器构建与发布 workflow

系统 SHALL 在 tag 推送时通过 `.github/workflows/release.yml` 构建 Gateway 和 Worker 容器镜像，推送到内部 registry，并通过 Trivy 扫描漏洞。

#### Scenario: 触发条件

- **GIVEN** release.yml
- **THEN** `on: { push: { tags: ['v*'] } }`

#### Scenario: 多平台构建

- **GIVEN** docker build 步骤
- **THEN** 用 `docker/setup-buildx-action@v3` 启用 buildx
- **AND** 默认构建 linux/amd64（v0.1 不需要 arm64）

#### Scenario: 镜像 tag 规则

- **WHEN** 推 tag `v0.1.0`
- **THEN** 镜像同时打：
  - `:v0.1.0`
  - `:0.1`
  - `:sha-{7位commit}`
- **AND** 不打 `:latest`

#### Scenario: Trivy 扫描

- **WHEN** 镜像构建完成
- **THEN** 运行 `aquasecurity/trivy-action`
- **AND** CRITICAL / HIGH 漏洞导致 job 失败
- **AND** SARIF 上传到 GitHub Security tab

### Requirement: Dockerfile 标准

系统 SHALL 为 Gateway 和 Worker 提供独立的多阶段 Dockerfile，基底使用 distroless static-debian12:nonroot 镜像。

#### Scenario: 多阶段构建

- **GIVEN** `Dockerfile.gateway` / `Dockerfile.worker`
- **THEN** 至少两阶段：
  - builder 阶段：`golang:1.26-alpine` 编译 binary
  - runtime 阶段：`gcr.io/distroless/static-debian12:nonroot`
- **AND** 最终镜像仅含 binary、默认配置文件、CA 证书（由 distroless 提供）

#### Scenario: ldflags 注入

- **WHEN** docker build 带 `--build-arg VERSION=v0.1.0 --build-arg COMMIT=abc1234`
- **THEN** `go build -ldflags` 注入版本元数据
- **AND** 镜像启动 `--version` 返回对应版本

#### Scenario: nonroot 用户

- **GIVEN** runtime 阶段
- **THEN** USER nonroot:nonroot
- **AND** binary 在 K8s 中不需要额外 securityContext 配置即可运行

### Requirement: .dockerignore 排除规则

系统 SHALL 在 `.dockerignore` 中排除不需要进入构建上下文的文件，加速 docker build。

#### Scenario: 排除列表

- **GIVEN** `.dockerignore`
- **THEN** 至少含：
  - `bin/`、`dist/`、`coverage.out`
  - `web/node_modules/`、`web/dist/`
  - `.git/`、`.github/`
  - `*.md`（除了 LICENSE）
  - `.idea/`、`.vscode/`
  - `test/`（测试 fixtures 不进镜像）

### Requirement: Dependabot 配置

系统 SHALL 配置 `.github/dependabot.yml` 自动更新 Go 依赖、npm 依赖、GitHub Actions 版本、Docker 基础镜像。

#### Scenario: 更新计划

- **GIVEN** `.github/dependabot.yml`
- **THEN** 至少配置 4 个 ecosystem：
  - `gomod`：weekly
  - `npm`（directory: `/web`）：weekly
  - `github-actions`：monthly
  - `docker`：monthly

#### Scenario: PR 标签

- **WHEN** dependabot 开 PR
- **THEN** 自动加 `dependencies` 标签
- **AND** 不自动合并（由 maintainer 审）

### Requirement: PR 模板与 CODEOWNERS

系统 SHALL 提供 PR 模板规范化变更描述，并通过 CODEOWNERS 在敏感目录强制要求 reviewer。

#### Scenario: PR 模板字段

- **GIVEN** `.github/pull_request_template.md`
- **THEN** 包含以下 section：
  - 变更描述
  - 关联 OpenSpec change-id（链接到 `openspec/changes/{id}/proposal.md`）
  - 测试方式
  - 风险评估

#### Scenario: CODEOWNERS 规则

- **GIVEN** `.github/CODEOWNERS`
- **THEN** 至少包含：
  - `* @agentmesh/maintainers`（默认）
  - `migrations/ @agentmesh/db-reviewers`
  - `configs/ @agentmesh/ops`
  - `openspec/ @agentmesh/architects`

### Requirement: Action 与工具版本锁定

系统 SHALL 在 GitHub Actions workflow 中使用稳定的主版本号（如 v4 / v5），关键 action 锁定 SHA 防供应链攻击。

#### Scenario: 大版本锁定

- **GIVEN** workflow YAML
- **THEN** 引用 action 使用形如 `actions/checkout@v4`、`actions/setup-go@v5`、`docker/build-push-action@v6`

#### Scenario: 关键 action SHA 锁定

- **GIVEN** 涉及凭证 / 镜像 push 的 action
- **THEN** SHALL 锁定到具体 SHA（如 `docker/build-push-action@a1b2c3d`）
- **AND** dependabot 自动跟进 SHA 升级

