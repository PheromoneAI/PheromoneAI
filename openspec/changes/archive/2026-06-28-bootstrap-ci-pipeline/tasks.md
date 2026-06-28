# Tasks

## 1. PR 触发 workflow

- [x] 1.1 创建 `.github/workflows/ci.yml`
- [x] 1.2 触发：`on: [pull_request, push: {branches: [main]}]`
- [x] 1.3 全局 env：`GO_VERSION: '1.26'`、`NODE_VERSION: '20'`、`PNPM_VERSION: '9'`
- [x] 1.4 并发限制：`concurrency: { group: ${{ github.workflow }}-${{ github.ref }}, cancel-in-progress: true }`

## 2. go-quality job

- [x] 2.1 ubuntu-latest runner
- [x] 2.2 步骤：
  - actions/checkout@v5
  - actions/setup-go@v5（带 cache: true）
  - 运行 `go mod download`
  - 运行 `make lint`（golangci-lint v2.12.2，Makefile 封装 bin/golangci-lint）
  - 运行 `make test`（含 `-race -coverprofile`）
  - actions/upload-artifact@v4 上传 coverage.out
- [x] 2.3 缓存 `~/.cache/golangci-lint` 加速 lint（+ `~/.cache/go-build`，key 含 .golangci.yml + go.sum）
- [x] 2.4 上传 coverage 报告：用 `gocov convert coverage.out | gocov-html > coverage.html` 作为 artifact

## 3. go-security job

- [x] 3.1 步骤：
  - checkout + setup-go
  - 运行 `gosec` 扫描全代码（securego/gosec@master，SARIF 输出，exclude test/migrations）
  - 运行 `govulncheck ./...`（golang/govulncheck-action@v1）
  - 输出 SARIF 上传到 Github Security tab（github/codeql-action/upload-sarif@v3）

## 4. web-quality job

- [x] 4.1 ubuntu-latest
- [x] 4.2 步骤：
  - checkout
  - pnpm/action-setup@v4（version 9）
  - actions/setup-node@v5，cache `pnpm`，cache-dependency-path `web/pnpm-lock.yaml`
  - `cd web && pnpm install --frozen-lockfile`
  - `pnpm typecheck`（= max setup && tsc --noEmit）
  - `pnpm lint`
  - `pnpm build`（= max build）
  - `pnpm test`（= vitest run）
  - 上传 `web/dist` 作为 artifact

## 5. migration-test job

- [x] 5.1 触发：PR + main；PR 上 `continue-on-error: true`（不阻塞，仅警告），main 上阻塞
- [x] 5.2 服务容器：**改用 testcontainers 自启 pgvector PG**（工程现状 test/dbtest 用 testcontainers，不配 `services:` 避免双重容器 + pgvector 镜像冲突）
- [x] 5.3 步骤：跑 `migrations` 包的 `TestMigrate_UpEnablesExtensions` + `TestMigrate_DownDropsExtensions`（-tags=integration），验证 up 启用 vector/uuid-ossp、down 回滚删除

## 6. integration-test job（仅 main / tag）

- [x] 6.1 触发：`if: github.event_name == 'push' && github.ref == 'refs/heads/main'`
- [x] 6.2 服务容器：**testcontainers 自启 PG + Redis**（test/dbtest，不配 `services:`）
- [x] 6.3 步骤：跑 `go test -tags=integration -timeout=15m ./test/...`
- [x] 6.4 超时 15 分钟（job `timeout-minutes: 15` + 测试 `-timeout=15m`）

## 7. container-build job（release）

- [x] 7.1 创建 `.github/workflows/release.yml`
- [x] 7.2 触发：`on: { push: { tags: ['v*'] } }`
- [x] 7.3 步骤：
  - checkout
  - pnpm + setup-node 构建 web → `web/dist`
  - matrix（admin/gateway/worker/cronjobs）docker build（Go 编译在 Dockerfile builder 阶段）
  - docker/setup-buildx-action@v3
  - docker/login-action@v3 登录 registry（vars.REGISTRY + secrets）
  - docker/build-push-action@v6 构建并 push（4 镜像并行）
  - docker/metadata-action@v5 生成 tag
  - aquasecurity/trivy-action 扫描镜像漏洞（CRITICAL/HIGH 阻塞，SARIF 上传）
- [x] 7.4 镜像 tag 策略（遵循 spec/design，**不打 latest**）：
  - `<registry>/agentmesh-<service>:v0.1.0`
  - `<registry>/agentmesh-<service>:0.1`
  - `<registry>/agentmesh-<service>:0`
  - `<registry>/agentmesh-<service>:sha-<7位短哈希>`

## 8. Dockerfile

- [x] 8.1 `Dockerfile.gateway`（多阶段，golang:1.26-alpine → distroless static-debian12:nonroot，ldflags 注入 `pkg/version`）
- [x] 8.2 `Dockerfile.worker` / `Dockerfile.admin` / `Dockerfile.cronjobs` 同结构（**4 个独立 Dockerfile**，按用户决策；admin 额外含 node 阶段构建 web/dist）
- [x] 8.3 `.dockerignore` 排除 `bin/`、`web/node_modules/`、`web/dist/`、`*.md`、`.git`、`coverage.out`、`.github/`、`test/`、`.idea/`、`.vscode/`（**保留 `migrations/`**——embed.go 编译期 `//go:embed *.sql` 依赖）

## 9. Dependabot

- [x] 9.1 `.github/dependabot.yml`：
  - go modules（/，weekly）
  - npm（/web，weekly）
  - github-actions（/，monthly）
  - docker（/，monthly）
  - 全部加 `dependencies` 标签，不自动合并

## 10. PR 模板与 CODEOWNERS

- [x] 10.1 `.github/pull_request_template.md`：变更描述 / 关联 OpenSpec change-id / 测试方式 / 风险评估 / 检查清单
- [x] 10.2 `.github/CODEOWNERS`：`* @agentmesh/maintainers`、`/migrations/ @agentmesh/db-reviewers`、`/configs/ @agentmesh/ops`、`/openspec/ @agentmesh/architects`、`/.github/ + /Dockerfile.* @agentmesh/maintainers @agentmesh/ops`

## 11. 工具版本固定

- [x] 11.1 GitHub Actions 全部使用 v 主版本（actions/checkout@v5、setup-go@v5、setup-node@v5、cache@v4、upload-artifact@v4、pnpm/action-setup@v4、docker/*@v3/v6、codeql/upload-sarif@v3、gosec@master、govulncheck-action@v1、trivy-action@master）；dependabot 跟进
- [x] 11.2 `make ci-local`：本地复现 CI（lint + test + web 全套 + migration up→down→up），不依赖 act，用 docker compose 起 PG

## 12. 文档

- [x] 12.1 `docs/operations.md` 增加"CI/CD 流水线"段（CI 5 job 表 + Release 4 镜像 + tag 策略 + 本地复现 + dependabot + PR 规范）
- [x] 12.2 README 加 CI / Release 状态 badge（占位仓库 agentmesh/agentmesh，开源后替换）

---

## 实现备注（偏离 spec/tasks 字面的决策）

1. **4 镜像 vs 2 镜像**：spec/proposal/tasks 原写 gateway + worker 两个 Dockerfile，按用户开场 prompt 要求（"CI 需构建 admin/gateway/worker/cronjobs 四个镜像"）扩展为 4 个独立 Dockerfile + release.yml matrix。
2. **不打 `:latest`**：task 7.4 提到 latest，但 design.md 与 spec 明确"不打 latest"，遵循 spec/design（`docker/metadata-action` `flavor: latest=false`）。
3. **ldflags 路径**：task 8.1 示例写 `main.version`，工程实际用 `pkg/version.{Version,Commit,BuildTime}`（Makefile 已确立），Dockerfile 对齐 pkg/version。
4. **testcontainers 替代 services 容器**：task 5.2/6.2 写 `services:` 容器，但 `test/dbtest` 已用 testcontainers 自启 pgvector PG + Redis，CI 沿用 testcontainers（更可靠，避免 pgvector 镜像 + 双重容器冲突）。runner 自带 Docker 引擎。
5. **golangci-lint v2**：spec 写 v1.63，但 v1.x 因依赖被删不可安装，前序会话已升 v2.12.2，CI 用 `make lint`（Makefile 封装），gosec 已内置于 golangci-lint（另独立 job 跑 securego/gosec 输出 SARIF）。
6. **migration-test 用包内测试**：直接跑 `migrations` 包的 `TestMigrate_*`（已验证 up/down 可逆 + 扩展启用/删除），等价于 spec 要求的 up→baseline→down→空 校验。
