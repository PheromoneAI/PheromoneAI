# Design Decisions

## CI 平台：GitHub Actions

GitHub Actions 是事实标准（即使内部用 GitLab CI 也通常会维护一份 Actions config）。本 proposal 默认 GitHub Actions，内部网部署可平移到 GitLab CI（语法不同但结构一致）。

## Job 拆分原则

按"快速 fail + 并行执行"：
- **go-quality / web-quality / go-security**：并行跑，任一失败立即标红
- **migration-test**：独立 job（依赖 PG 容器），失败也不阻塞其他 job
- **integration-test**：耗时长（5-15 min），仅 main 跑，PR 不阻塞
- **container-build**：仅 tag 跑

PR 期间最快得到反馈，main 期间做更深入校验。

## 镜像基底：distroless

| 选项 | 大小 | 安全面 | 调试便利 |
|------|------|--------|---------|
| alpine | ~5MB + Go binary | musl 偶有兼容问题 | 有 shell |
| scratch | ≈ binary 大小 | 最小 | 无 shell，无 CA |
| **distroless/static-debian12:nonroot** | ~2MB + binary | ⭐ 最小攻击面 | 无 shell |

**选 `gcr.io/distroless/static-debian12:nonroot`**：
- 比 scratch 多了 CA 根证书（HTTPS 调用必需）和 timezone 数据
- 比 alpine 安全（musl libc vs glibc 兼容问题）
- nonroot 用户默认（避免 K8s securityContext 报警）

pheromoneai Go binary 静态编译（CGO_ENABLED=0），不需要 libc。如果将来需要 cgo（如调用 pgvector C 库），可换 `distroless/cc-debian12`。

## Trivy 扫描镜像

`aquasecurity/trivy-action@master`：扫描镜像漏洞（OS package + Go 依赖），输出 SARIF 上传到 GitHub Security tab。

- CRITICAL / HIGH 级别漏洞阻塞 release（exit code 非 0）
- MEDIUM / LOW 仅记录（在 dependabot 流程处理）

## govulncheck vs gosec

- **gosec**：静态分析（如 SQL 注入 / 弱加密 / 硬编码密钥）
- **govulncheck**：依赖漏洞库扫描（与 NVD CVE 对齐）

两者互补，都跑。

## DB 迁移测试

每个 PR 都验证：
1. `migrate up` 从空 DB 到最新 schema 成功
2. `migrate down` 从最新 schema 回滚到空成功
3. `pg_dump --schema-only` 与提交的 baseline 一致

**理由**：migration 的可逆性是生产 rollback 安全的前提，CI 必须把关。

## 缓存策略

| 缓存项 | Key | TTL |
|--------|-----|-----|
| Go module | `~/go/pkg/mod` by `go.sum` | 7 天 |
| pnpm store | `~/.local/share/pnpm/store` by `pnpm-lock.yaml` | 7 天 |
| golangci-lint cache | `~/.cache/golangci-lint` by `.golangci.yml` + go.sum | 14 天 |
| Docker layer | buildx cache | 14 天 |

设置 `actions/cache@v4` 的 restore-keys fallback，让局部 invalidate 不全量重下。

## 镜像 tag 策略

```
v0.1.0 → release.yml 触发：
  registry/pheromoneai-gateway:v0.1.0
  registry/pheromoneai-gateway:0.1
  registry/pheromoneai-gateway:0
  registry/pheromoneai-gateway:sha-abc1234

main 分支 push：
  registry/pheromoneai-gateway:main
  registry/pheromoneai-gateway:sha-abc1234
  （不打 latest，避免 K8s 滚动更新混乱）
```

**不用 `latest` 浮动 tag** 生产环境：明确 tag 才能 rollback 到精确版本。

## 工具版本锁定

GitHub Actions 配 SHA：
- v4 / v5 大版本是稳定的
- 关键 action（如 docker/build-push-action）锁 SHA 防供应链攻击
- dependabot 自动跟进升级

## Dependabot 节奏

- Go modules：weekly（生态稳定，但定期升）
- npm：weekly（前端依赖更新快）
- github-actions：monthly
- docker：monthly

每周一早上 dependabot PR 自动 fire，由 maintainer 合并。

## PR 标准化

PR template 强制：
- 关联 OpenSpec change-id（自动检查存在）
- 测试方式说明
- 风险评估（数据库变更、性能影响）

CODEOWNERS 在敏感目录强制要求 reviewer：
- `migrations/` 必须 DB 评审
- `configs/` 必须 ops 评审

## 暂不引入

| 工具 | 理由 |
|------|------|
| Codecov / Coveralls | 上传外部服务有隐私顾虑，coverage 作为 artifact 内部存放 |
| pre-commit hook (husky) | CI 已 enforce，本地 hook 容易被绕过 |
| Semantic Release | v0.1 手工打 tag，Conventional Commits 已够 |
| Renovate | dependabot 已够 |
| sonarcloud | 评估 ROI 不高 |
