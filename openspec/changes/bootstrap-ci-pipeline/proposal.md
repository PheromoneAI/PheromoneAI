# Change: CI/CD Pipeline

## Why

骨架完成后，需要在合并前自动跑：Go lint + 测试 + 构建 + Web lint + 构建 + 漏洞扫描 + 镜像 build。CI 流水线决定团队协作效率和质量底线，与骨架同期落地避免后期补救。

## What Changes

- 新增能力 `ci-pipeline`：基于 GitHub Actions 的多 job 流水线
- 触发：PR 提交、push 到 main、tag 推送
- 跑 4 个并行 job：
  1. **go-quality**: setup-go + go mod download + lint + test + coverage 上传
  2. **go-security**: gosec + govulncheck（Go 漏洞扫描）
  3. **web-quality**: pnpm install + typecheck + lint + build
  4. **container-build**: 构建 gateway / worker 镜像 + Trivy 扫描 + push 到内部 registry（仅 main / tag）
- DB 迁移测试：起 ephemeral PG，跑 `migrate up` + `migrate down` 验证可逆性
- 集成测试 job（用 testcontainers）跑核心流程冒烟，仅 main/tag 触发，节省 PR 时间
- 缓存策略：go module / pnpm store / docker layer / lint cache

## Impact

- 影响 spec：新增 `ci-pipeline`
- 影响代码：
  - 新建 `.github/workflows/ci.yml`（PR + push 触发）
  - 新建 `.github/workflows/release.yml`（tag 触发，构镜像 + push）
  - 新建 `.github/dependabot.yml`（依赖更新）
  - 新建 `.github/CODEOWNERS`
  - 新建 `Dockerfile.gateway`、`Dockerfile.worker`、`.dockerignore`
  - 新建 `.github/pull_request_template.md`

## Dependencies

- `bootstrap-go-monorepo`
- `bootstrap-config-and-logging`
- `bootstrap-postgres-and-redis`
- `bootstrap-http-server`
- `bootstrap-web-skeleton`

## Non-goals

- 不实现自动部署到 K8s（运维 proposal 处理 ArgoCD / Helm release）
- 不引入 Renovate / commitlint Bot（dependabot 已够）
- 不做 e2e 测试（v0.1 用集成测试覆盖核心流程，浏览器 e2e 留 v0.2）
- 不接入 Codecov / Coveralls 等外部服务（coverage 文件作为 artifact 上传，结果在 PR 评论里）
