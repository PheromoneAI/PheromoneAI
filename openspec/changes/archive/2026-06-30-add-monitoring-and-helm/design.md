# Design Decisions

## 4 进程拆分与端口分配

```
admin     :8080  ← B 端后台 + Web (JWT)         高频迭代
gateway   :8081  ← 外部 API + A2A + 分享 (Bearer/HMAC)  低频稳定
worker    :8090  ← eino + /health + /metrics    中频
cronjobs  ─       ← K8s CronJob 短任务         任务级
```

详细路由归属表见 `openspec/ARCHITECTURE.md`。

## /metrics 端口分离

| 服务 | 业务端口 | metrics 路径 |
|------|---------|-------------|
| admin | 8080 | 8080/metrics（同端口）|
| gateway | 8081 | 8081/metrics（同端口）|
| Worker | — | 8090/metrics（与 /health 同 server）|
| CronJobs | — | 通过 Pushgateway |

admin / gateway 业务和 metrics 复用各自业务端口：

- 同进程 HTTP server，简化部署
- NetworkPolicy 按 path 限制（仅 Prometheus 访问 /metrics）

Worker 完全独立 8090：

- Worker 无业务端口
- /health + /metrics 共享独立 mux

CronJobs 用 Pushgateway：

- 短任务，Prometheus 抓取窗口可能错过
- Pushgateway 是 Prometheus 官方推荐方案

## admin vs gateway 物理隔离收益

| 维度 | 隔离收益 |
|------|---------|
| 发布节奏 | admin 周级，gateway 季度级；互不打扰 |
| 滚动重启 | admin 滚动重启不影响外部 Bearer 客户端 / SSE 连接 |
| 资源配额 | admin / gateway 各自 HPA + Limits，避免相互挤压 |
| 故障爆炸半径 | admin 内 bug 不传染到外部 API |
| 安全分级 | gateway 直接对外，admin 可仅内网；NetworkPolicy 不同 |
| Ingress | 独立域名（pheromoneai.example.com vs api.pheromoneai.example.com） |

部署成本（vs 不拆）：
- 多一个 Deployment / Service / Ingress / PDB
- 多一份 Pod 资源占用（~200MB × 2 副本 = 400MB）
- 单仓库单镜像，代码维护成本零

性价比明显正向。

## Pushgateway 单点风险

| 风险 | 缓解 |
|------|------|
| Pushgateway 宕机 | metrics 丢失，但不影响业务 |
| Pushgateway 持久化 | v0.1 不持久化（重启丢历史） |
| 重启后旧任务指标残留 | 用 instance label 区分，过期自动清 |

接受 metrics 偶发丢失（不是关键路径）。

## Grafana Dashboard 来源

| 来源 | 取舍 |
|------|------|
| 手工设计 | 工作量大但贴业务 |
| 从开源借用 | 节省时间，但与业务指标不匹配 |
| 自动生成 | 工具复杂 |

**采纳**：手工设计 4 个核心 Dashboard。其他可由 Grafana 用户自行 ad-hoc 创建。

4 个 Dashboard：

| Dashboard | 受众 |
|-----------|------|
| pheromoneai-overview | SRE / 运维（含 admin / gateway 流量对比）|
| pheromoneai-agent-detail | Agent Admin |
| pheromoneai-eval | Team Owner |
| pheromoneai-quota | Team Admin |

## 告警严重级别

| 级别 | 响应时间 | 渠道 |
|------|---------|------|
| P1 | < 5 分钟 | 电话 / 飞书 @所有 |
| P2 | < 1 小时 | 飞书 / 邮件 |
| P3 | < 1 工作日 | 邮件 |

按 spec 各 proposal 已定义对应级别。admin / gateway 各自的 readiness 失败均 P1（因为前者影响 Web 用户，后者影响外部集成）。

## Helm Chart 依赖管理

| 依赖 | 来源 | 取舍 |
|------|------|------|
| PostgreSQL | bitnami/postgresql | 生产用；可关闭，连外部 PG |
| Redis | bitnami/redis | 生产用；可关闭 |
| MinIO | minio/minio | 开发用；生产推荐 S3 |
| Pushgateway | prometheus-community | metrics 推送 |

v0.1 Chart 提供 all-in-one 体验。生产环境用户可：

```yaml
postgresql:
  enabled: false
externalPostgres:
  host: ...
  port: 5432
  ...
```

## 镜像策略

| 镜像 | 大小 |
|------|------|
| admin | distroless static-debian12:nonroot ~30MB |
| gateway | 同上 ~30MB |
| worker | 同上 ~30MB |
| cronjobs | 同上 ~30MB |
| web (静态) | nginx-alpine ~20MB |

**v0.1 推荐方案**：4 个独立镜像（每个 binary 一个），让 admin 的高频迭代不污染 gateway 镜像缓存。

替代方案：单 binary multi-call（一个镜像，按 args 切分）：

```
pheromoneai:0.1.0
  - entrypoint: /pheromoneai
  - args: ["admin"] | ["gateway"] | ["worker"] | ["cronjobs", "-task=..."]
```

合并镜像可减少 CI 时间 / 仓库存储，但 admin 频繁 patch 会重发整个镜像（包括 gateway 不需要的部分）。

v0.1 选独立镜像，节奏隔离更彻底；v0.2 视构建时长再考虑合并。

## 安全 hardening

| 项 | v0.1 |
|---|------|
| runAsNonRoot | true |
| readOnlyRootFilesystem | true |
| allowPrivilegeEscalation | false |
| capabilities | drop ALL |
| seccompProfile | RuntimeDefault |

distroless 镜像默认 nonroot，符合上述。

`/tmp` 通过 emptyDir 挂载（避免 root fs 锁定）。

## NetworkPolicy

| Pod | Ingress | Egress |
|-----|---------|--------|
| admin | Web Ingress + 内网管理流量 | PG / Redis / MinIO / OIDC（GitHub OAuth） |
| gateway | 外部 Ingress 0.0.0.0 | PG / Redis / LLM API / MCP / OIDC（含 ref_token 校验） |
| Worker | Prometheus :8090 + 内部 admin/gateway 触发 | PG / Redis / MCP / LLM API |
| CronJobs | — | PG / Redis / Pushgateway |
| /metrics | Prometheus only | — |

NetworkPolicy 策略写在 Helm Chart 中（开关 `networkPolicy.enabled=true`）。

**关键差异**：admin 不直接调外部 LLM API（写 runs 表后由 Worker 调），故 egress 收紧；gateway 同样不直接调（请求经 runs 表流转），但需要外部 ref_token 验签端点不暴露危险。

## ConfigMap 不含 Secret

`config.yaml` 在 ConfigMap：

- 业务参数（重试次数 / 超时 / 阈值 / admin 与 gateway 各自 http 配置）

`Secret` 单独：

- JWT_SECRET（admin / gateway 共享，用于 OIDC + Service Token 互验）
- MODEL_ENCRYPTION_KEY
- AGENT_SK_ENCRYPTION_KEY
- DB / Redis 密码
- OIDC client_secret（仅 admin 用）
- LLM API Keys（按 Team 加密存 DB，非 Secret）

通过 K8s Secret 或外部 Sealed Secrets / Vault 注入。admin / gateway / worker / cronjobs 四个 Deployment 引用同一 Secret。

## chart 测试

`helm template` 本地验证 → minikube 部署 → chart-testing CI：

- lint
- install
- delete
- 跑 helm test（如 Pod readiness 检查）

## 独立发布节奏支持

values.yaml 允许 admin / gateway 独立 image tag override：

```yaml
admin:
  image:
    tag: 0.1.0-rc.3   # 高频 patch
gateway:
  image:
    tag: 0.1.0        # 稳定不变
```

`helm upgrade --set admin.image.tag=0.1.0-rc.4` 仅滚动重启 admin Pod，gateway / worker 完全不动。

这是拆分架构的核心运维收益。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| OpenTelemetry SDK | v0.2 接入（trace_id 已留） |
| Argo Rollouts | 滚动更新 K8s 默认够 |
| Linkerd / Istio | 服务网格 v0.2 |
| sealed-secrets | 部署方自由选择 |
| external-dns | 部署方自由选择 |
| single multi-call binary | 独立镜像便于节奏隔离，v0.2 视构建时长再考虑 |
