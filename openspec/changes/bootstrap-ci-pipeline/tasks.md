# Tasks

## 1. PR 触发 workflow

- [ ] 1.1 创建 `.github/workflows/ci.yml`
- [ ] 1.2 触发：`on: [pull_request, push: {branches: [main]}]`
- [ ] 1.3 全局 env：`GO_VERSION: '1.26'`、`NODE_VERSION: '20'`、`PNPM_VERSION: '9'`
- [ ] 1.4 并发限制：`concurrency: { group: ${{ github.workflow }}-${{ github.ref }}, cancel-in-progress: true }`

## 2. go-quality job

- [ ] 2.1 ubuntu-latest runner
- [ ] 2.2 步骤：
  - actions/checkout@v4
  - actions/setup-go@v5（带 cache: true）
  - 运行 `go mod download`
  - 运行 `make lint`（依赖 golangci-lint v1.63.x，通过缓存的 tools 安装）
  - 运行 `make test`（含 `-race -coverprofile`）
  - actions/upload-artifact@v4 上传 coverage.out
- [ ] 2.3 缓存 `~/.cache/golangci-lint` 加速 lint
- [ ] 2.4 上传 coverage 报告：用 `gocov-html` 生成 HTML 作为 artifact

## 3. go-security job

- [ ] 3.1 步骤：
  - checkout + setup-go
  - 运行 `gosec` 扫描全代码（已在 lint 中跑，此处独立 job 是为了让安全 finding 单独展示）
  - 运行 `govulncheck ./...`（Go 官方漏洞扫描）
  - 输出 SARIF 上传到 Github Security tab

## 4. web-quality job

- [ ] 4.1 ubuntu-latest
- [ ] 4.2 步骤：
  - checkout
  - actions/setup-node@v4，cache `pnpm`
  - 安装 pnpm via `pnpm/action-setup@v4`
  - `cd web && pnpm install --frozen-lockfile`
  - `pnpm typecheck`
  - `pnpm lint`
  - `pnpm build`（验证生产构建无错）
  - 上传 `web/dist` 作为 artifact（可选）

## 5. migration-test job

- [ ] 5.1 触发：仅 main / pull_request（不阻塞，但发现退化）
- [ ] 5.2 服务容器：
```yaml
services:
  postgres:
    image: postgres:16-alpine
    env: { POSTGRES_PASSWORD: postgres, POSTGRES_DB: agentmesh_test }
    ports: ['5432:5432']
    options: >-
      --health-cmd pg_isready --health-interval 10s --health-timeout 5s --health-retries 5
```
- [ ] 5.3 步骤：
  - 安装 golang-migrate CLI
  - 启用 pgvector 扩展（pgvector docker image 或 manual install）
  - `migrate -path migrations -database $DATABASE_URL up`
  - 校验最终 schema 与预期一致（执行 `pg_dump --schema-only` 与 baseline 对比）
  - `migrate -path migrations -database $DATABASE_URL down` 全部回滚
  - 校验回滚后表为空

## 6. integration-test job（仅 main / tag）

- [ ] 6.1 触发：`if: github.event_name == 'push' && github.ref == 'refs/heads/main'`
- [ ] 6.2 服务容器：postgres + redis（同上）
- [ ] 6.3 步骤：跑 `go test -tags=integration ./test/...`
- [ ] 6.4 超时 15 分钟

## 7. container-build job（release）

- [ ] 7.1 创建 `.github/workflows/release.yml`
- [ ] 7.2 触发：`on: { push: { tags: ['v*'] } }`
- [ ] 7.3 步骤：
  - checkout
  - setup-go + setup-node + pnpm
  - 构建 web → `web/dist`
  - 构建 gateway / worker Go binary
  - docker/setup-buildx-action@v3
  - docker/login-action@v3 登录内部 registry（用 secrets）
  - docker/build-push-action@v6 构建并 push 两个镜像
  - aquasecurity/trivy-action 扫描镜像漏洞
- [ ] 7.4 镜像 tag 策略：
  - `<registry>/agentmesh-gateway:v0.1.0`
  - `<registry>/agentmesh-gateway:latest`（仅在 main 自动 tag）
  - `<registry>/agentmesh-gateway:sha-<7位短哈希>`

## 8. Dockerfile

- [ ] 8.1 `Dockerfile.gateway`（多阶段）：
```dockerfile
FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
RUN go build -trimpath -ldflags "-X main.version=${VERSION} -X main.commit=${COMMIT}" -o /out/gateway ./cmd/gateway

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/gateway /gateway
COPY configs/default.yaml /etc/agentmesh/default.yaml
USER nonroot:nonroot
ENTRYPOINT ["/gateway"]
```
- [ ] 8.2 `Dockerfile.worker` 同结构
- [ ] 8.3 `.dockerignore` 排除 `bin/`、`web/node_modules/`、`web/dist/`、`*.md`、`.git`、`coverage.out`

## 9. Dependabot

- [ ] 9.1 `.github/dependabot.yml`：
  - go modules（每周）
  - npm（`web/`，每周）
  - github-actions（每月）
  - docker（每月）

## 10. PR 模板与 CODEOWNERS

- [ ] 10.1 `.github/pull_request_template.md`：
  - 变更描述 / 关联 OpenSpec change-id / 测试方式 / 风险评估
- [ ] 10.2 `.github/CODEOWNERS`：
  - `* @agentmesh/maintainers`
  - `migrations/ @agentmesh/db-reviewers`
  - `configs/ @agentmesh/ops`

## 11. 工具版本固定

- [ ] 11.1 GitHub Actions 全部使用主 SHA 或 v 主版本（如 actions/checkout@v4）
- [ ] 11.2 写一个 `make ci-local`：本地复现 CI 流水（用 act 或者直接 docker 跑）

## 12. 文档

- [ ] 12.1 `docs/operations.md` 增加"CI/CD 流水线"段
- [ ] 12.2 README 加 CI 状态 badge
