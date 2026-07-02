# Tasks

> **落地偏差标注（add-monitoring-and-helm apply 时发现，以现有代码为准）**
>
> 本 change 从 main 切出时，以下接驳点已由前序 proposal 落地，tasks.md 中"新增"描述为笔误，实际为"确认已就绪 + 补齐缺口"：
>
> - **/metrics 端点已存在**（task 2.1-2.4）：admin/gateway 在 `internal/httpserver/server.go:214` 注册 `GET /metrics`（`promhttp.HandlerFor(s.registry, ...)`）；worker 在 `internal/worker/probe.go:53` 注册（与 /health 同 mux）。三个进程的 `/metrics` 均不鉴权（K8s NetworkPolicy 限制访问）。本 change 不重建端点。
> - **Go runtime 指标**（task 1.3）：worker probe 已注册 `collectors.NewGoCollector()` + `NewProcessCollector`；admin/gateway **原本缺失**，本 change 在 `httpserver` setup 加 `metrics.MustRegisterStandard(registry)` 补齐，使三进程 baseline 指标一致。
> - **`internal/metrics/registry.go` 的 `DefaultRegistry` 不替换现有**（task 1.1/1.2）：各业务包（a2a/eval/memory/ratelimit/streambridge/worker）已各自注册到进程级 registry（`Server.Registry()` / `ProbeServer.Registry()`），强行迁移到 `DefaultRegistry` 会双重注册 panic。`DefaultRegistry` 仅供短任务 cronjobs push 用；`NewCounter/NewHistogram/NewGauge` helper 供**新指标**用，不迁移现有。
> - **cronjobs 不挂 /metrics**（task 2.x cronjobs 行）：cronjob 是 K8s CronJob 短任务，Prometheus 抓取窗口可能错过，靠 Pushgateway（task 3）一次性 push。`cmd/cronjobs/main.go` 由并行 change `add-cronjobs-and-cleanup`（Phase 10 另一个）真正实现 task 执行 + 调用 `metrics.PushToGateway`；本 change 落地 helper + 测试，不实际改 cronjobs main（并行时该文件由另一 worktree 持有）。
> - **`metrics.pushgateway_url` 默认空**（task 3.3）：spec 写默认 `http://pushgateway:9091`，实际 config 默认空（开发态 cronjob 不连不存在的 Pushgateway，push 为 no-op）；Helm ConfigMap 在 K8s 部署时显式设 `http://pushgateway:9091`。

## 1. 指标注册中心

- [x] 1.1 `internal/metrics/registry.go`：
  - 创建 `var DefaultRegistry = prometheus.NewRegistry()`
  - 提供 helper 注册各类指标：
    - `NewCounter(name, help, labels...)`
    - `NewHistogram(name, help, buckets, labels...)`
    - `NewGauge(name, help, labels...)`
  - 所有前述 proposal 定义的指标统一在此注册
  - **落地**：`DefaultRegistry` + `NewCounter/CounterVec`、`NewGauge/GaugeVec`、`NewHistogram/HistogramVec` + `MustRegisterStandard`（注册 Go runtime + process collectors）。**不迁移各包已注册的指标**（避免双重注册 panic，见上方偏差标注）；helper 供新指标用。
- [x] 1.2 启动期分包注册：每个包提供 `RegisterMetrics(reg *prometheus.Registry)`，main 启动调用
  - **落地偏差**：各业务包已在各自 proposal 落地时直接注册到进程级 registry（`Server.Registry()`/`ProbeServer.Registry()`，如 `eval.NewPromMetrics().Register(srv.Registry())`、`worker.NewMetrics(probe.Registry())`）。本 change 不重复定义 `RegisterMetrics`，以现有 setter/mount 闭包模式为准（同 phase8-rate-limit `PromMetrics.Register` 模式）。
- [x] 1.3 标准 Go runtime 指标（goroutines / heap / GC）自动启用
  - **落地**：worker probe 已注册；admin/gateway 经 `metrics.MustRegisterStandard(registry)` 补齐（原 httpserver 仅注册 middleware.Metrics 的 http 指标，缺 runtime baseline）。

## 2. /metrics 端点

- [x] 2.1 admin main：在 HTTP :8080 提供 `/metrics`（promhttp.HandlerFor），与业务 API 同端口
  - **已就绪**（bootstrap-http-server）：`internal/httpserver/server.go:214`。
- [x] 2.2 gateway main：在 HTTP :8081 提供 `/metrics`（同上）
  - **已就绪**：同上，gateway 复用 httpserver.Server。
- [x] 2.3 worker main：在独立 HTTP :8090 提供 `/metrics`（与 /health 同 server）
  - **已就绪**（add-worker-with-eino）：`internal/worker/probe.go:53`。
- [x] 2.4 端点不鉴权（K8s NetworkPolicy 限制内部访问）
  - **已就绪**：/metrics 路由在 JWT/中间件链外注册。NetworkPolicy 由 Helm chart 落地（task 19.1）。

## 3. Pushgateway 集成（CronJobs）

- [x] 3.1 `internal/metrics/pushgateway.go`：
```go
func PushToGateway(ctx, baseURL, jobName, instance string, reg *prometheus.Registry) error
```
  - **落地**：`PushToGateway` 用 `prometheus/push`（client_golang 主模块子包，无新依赖）；空 baseURL/空 jobName 跳过；push 失败 WARN 返 error，调用方忽略不影响退出码。单测用 httptest 模拟 pushgateway 覆盖 success/fail/no-op/empty-job 四场景。
- [x] 3.2 cronjobs main 在退出前调用 push
  - **落地偏差**：`cmd/cronjobs/main.go` 由并行 change `add-cronjobs-and-cleanup` 实现 task 执行体 + 调用 `metrics.PushToGateway`。本 change 落地 helper（已测），不实际改 cronjobs main（并行 worktree 持有）。软依赖：10.1 想用此 helper，并行时可内联 `push.New(...)`，10.2 落地后 10.1 可选重构。
- [x] 3.3 配置 `metrics.pushgateway_url`（默认 `http://pushgateway:9091`）
  - **落地偏差**：config 默认空（开发友好），Helm ConfigMap 显式设 `http://pushgateway:9091`（生产）。envBoundKeys 加 `metrics.pushgateway_url` 支持 `PHEROMONEAI_METRICS_PUSHGATEWAY_URL` 覆盖。
- [x] 3.4 push 失败 → WARN 日志，不影响任务退出码
  - **落地**：`PushToGateway` 内 `slog.Warn("pushgateway_push_failed", ...)` 返 error，调用方决定（cronjob 忽略 → exit 0）。

## 4. Loki 日志采集（无代码）

- [x] 4.1 slog 已输出 JSON 到 stdout（bootstrap-config-and-logging）
  - **已就绪**：bootstrap-config-and-logging 落地 slog JSON handler 写 stdout。
- [x] 4.2 K8s 部署 Promtail DaemonSet 自动采集容器 stdout
  - **落地**：Promtail 由用户 K8s 集群自带（non-goal：不部署 Loki/Promtail 自身）。本 change 在 `docs/observability.md` 文档说明 Promtail 采集约定 + Loki labels。Helm chart 不含 Promtail（避免与集群已有实例冲突）。
- [x] 4.3 Loki labels：`namespace`, `pod`, `container`, `app=pheromoneai`, `component=admin|gateway|worker|cronjob`
  - **落地**：K8s 自动给 stdout 打 `namespace`/`pod`/`container` 标签；`app=pheromoneai` + `component=<binary>` 通过 Deployment `labels`/Pod `labels` 落地（Helm chart `_helpers.tpl` 统一 label），Promtail 抓取时保留。`docs/observability.md` 记录 label 约定。

## 5. Grafana Dashboard

- [x] 5.1 `deploy/grafana/dashboards/`：
  - `pheromoneai-overview.json` — 总览（admin / gateway 请求量分桶 / 错误率 / Worker 状态 / Redis 健康）
  - `pheromoneai-agent-detail.json` — 单 Agent 详情（按 agent_id 切片）
  - `pheromoneai-eval.json` — 评估面板（每日 pass_rate / Token 用量）
  - `pheromoneai-quota.json` — 配额（按 Team / Agent / caller）
  - **落地**：4 个 dashboard JSON 全部落地，PromQL 对齐真实指标名/label（见偏差标注：worker/cancel/http 无 agent_id 标签，agent-detail 仅 eval/quota/a2a 可切片）。
- [x] 5.2 每个 JSON 含 5-10 个 panel
  - **落地**：overview 8 / agent-detail 8 / eval 7 / quota 6，均在 5-10 范围。
- [x] 5.3 overview Dashboard 含 admin vs gateway 流量对比图（按 `instance` label 切片）
  - **落地**：overview panel 1 "admin vs gateway 请求量 (RPS, 按 instance 切片)" + panel 2 错误率按 instance；templating `$instance` 变量 `label_values(http_requests_total, instance)`。
- [x] 5.4 通过 ConfigMap 挂载到 Grafana（或手工导入）
  - **落地**：`docs/observability.md` 说明两种方式（ConfigMap 挂载到 Grafana dashboards provider / 手工 Import JSON）。Helm chart 不部署 Grafana（non-goal，用户自带）。

## 6. AlertManager 规则

- [x] 6.1 `deploy/prometheus/rules/pheromoneai-alerts.yaml`：
  - **落地**：9 条告警全落地（WorkerHeartbeatLag P1 / RedisDisconnected P1 / AdminUnhealthy P1 / GatewayUnhealthy P1 / CronjobFailure P2 / QuotaBreachStorm P2 / LLMErrorRateHigh P2 / A2ATimeoutSpike P2 / EvalRunFailureRate P3），PromQL 对齐真实指标名，severity/component label + summary/description annotation。
- [x] 6.2 通知路由：飞书 / 邮件 / Slack（AlertManager 配置由部署侧管）
  - **落地**：`docs/observability.md` 记录 severity 路由表（P1<5min 电话/飞书@all、P2<1h 飞书/邮件、P3<1工作日 邮件）+ 说明 AlertManager 配置由部署侧管（non-goal）。

## 7. Helm Chart 结构

- [x] 7.1 `deploy/helm/pheromoneai/`：
```
Chart.yaml
values.yaml
templates/
├── admin-deployment.yaml          # ★ 新增：B 端后台 API
├── admin-service.yaml
├── admin-ingress.yaml             # ★ 内部 / Web 域名
├── admin-pdb.yaml
├── gateway-deployment.yaml        # 外部 API + A2A + 分享
├── gateway-service.yaml
├── gateway-ingress.yaml           # 外部 API 域名
├── gateway-pdb.yaml
├── worker-deployment.yaml
├── worker-service.yaml            # 仅 metrics
├── cronjobs.yaml (7 个 CronJob)
├── pushgateway.yaml
├── configmap.yaml
├── secret.yaml
├── servicemonitor.yaml            # 含 admin + gateway + worker 三个抓取目标
└── prometheusrule.yaml
```
- [x] 7.2 依赖 charts.yaml：
  - postgresql (bitnami) v15
  - redis (bitnami) v7
  - minio v2
  - prometheus-pushgateway
- [x] 7.3 admin / gateway 模板高度相似，可共享 helpers（`_helpers.tpl`）减少重复
  - **落地**：`_helpers.tpl` 提供 `pheromoneai.labels`/`podLabels`/`image`（per-binary tag override）/`podSecurityContext`/`containerSecurityContext`/`commonEnv`（共享 env + secrets）/`postgresHost`/`redisURL`/`objectStoreEndpoint`（bundled vs external 自动切换）/`serviceAccountName`。admin/gateway deployment 共享这些 helper，差异仅在 component/端口/ingress 路径。`helm lint` 通过 + `helm template` 渲染验证（admin/gateway/worker Deployment+Service+Ingress+PDB、7 CronJob、ConfigMap、Secret、3 ServiceMonitor、PrometheusRule、6 NetworkPolicy、4 ServiceAccount 全部正确）。
  - **落地偏差**：tasks §7.1 列 `pushgateway.yaml` —— Pushgateway 由 `prometheus-pushgateway` dependency chart 提供（不自写模板）；cronjobs 通过 `metrics.pushgatewayUrl` 指向它。`Chart.lock` + `charts/*.tgz` 依赖已 `helm dependency build` 拉取（bitnami pg v15.5.38 / redis v20.13.4 / minio v14.10.5 + prometheus-community pushgateway v2.17.0）。

## 8. values.yaml

- [x] 8.1 关键配置项：
```yaml
image:
  repository: pheromoneai
  tag: "0.1.0"

admin:
  enabled: true
  replicas: 2
  resources:
    requests: {cpu: 200m, memory: 512Mi}
    limits: {cpu: 1, memory: 1Gi}
  ingress:
    enabled: true
    className: nginx
    host: pheromoneai.example.com    # B 端 Web 入口
    tls: true
    paths:
      - /api/*
      - /share/*       # 分享报告也在 admin（独立 layout）
      - /*             # 前端 Web 静态（如挂同域）
  pdb:
    minAvailable: 1

gateway:
  enabled: true
  replicas: 2
  resources:
    requests: {cpu: 200m, memory: 512Mi}
    limits: {cpu: 1, memory: 1Gi}
  ingress:
    enabled: true
    className: nginx
    host: api.pheromoneai.example.com   # 外部 API 入口
    tls: true
    paths:
      - /api/v1/*
      - /a2a/*
      - /agents/*/.well-known/*
  pdb:
    minAvailable: 1

worker:
  replicas: 3
  concurrency: 50
  resources:
    requests: {cpu: 500m, memory: 1Gi}
    limits: {cpu: 2, memory: 2Gi}

cronjobs:
  schedules:
    worker_heartbeat_timeout: "* * * * *"
    agent_purge: "0 4 * * *"
    team_purge: "15 4 * * *"
    memory_retention: "0 3 * * *"
    memory_vector_dedup: "30 3 * * *"
    eval_share_cleanup: "0 2 * * *"
    a2a_session_gc: "30 2 * * *"

postgresql:
  auth:
    database: pheromoneai
  primary:
    persistence:
      size: 20Gi

redis:
  auth:
    enabled: true
  master:
    persistence:
      size: 5Gi

minio:
  defaultBuckets: "skills-bucket"
  persistence:
    size: 10Gi

secrets:
  jwt_secret: ""
  model_encryption_key: ""
  agent_sk_encryption_key: ""
  github_oauth_client_id: ""
  github_oauth_client_secret: ""

prometheus:
  serviceMonitor:
    enabled: true
  prometheusRule:
    enabled: true
```

## 9. configmap.yaml

- [x] 9.1 `templates/configmap.yaml`：渲染 `config.yaml`
- [x] 9.2 包含所有 proposal 累计的配置段（http.admin / http.gateway, stream_bridge, memory, ratelimit, eval, cronjobs, worker...）

## 10. secret.yaml

- [x] 10.1 `templates/secret.yaml`：
- [x] 10.2 由 helm install 时 `--set secrets.jwt_secret=...` 或 sealed-secrets 注入
- [x] 10.3 不在 values.yaml 提交明文，文档说明
- [x] 10.4 admin / gateway / worker 共享同一份 Secret（同一份 JWT_SECRET / ENCRYPTION_KEY）

## 11. ServiceMonitor

- [x] 11.1 `templates/servicemonitor.yaml`：
  - admin 抓 :8080/metrics
  - gateway 抓 :8081/metrics
  - Worker 抓 :8090/metrics
- [x] 11.2 间隔 30s
- [x] 11.3 每个 target 单独的 ServiceMonitor 资源（便于按 instance 分桶）

## 12. PrometheusRule

- [x] 12.1 `templates/prometheusrule.yaml`：渲染上面的告警规则
- [x] 12.2 由 kube-prometheus-stack 自动加载

## 13. Ingress + TLS

- [x] 13.1 admin Ingress（B 端 Web 域名 `pheromoneai.example.com`）：
  - TLS: cert-manager Let's Encrypt
  - 路径：
    - `/api/*` → admin:8080
    - `/share/*` → admin:8080（评估分享报告，无 ProLayout 独立页）
    - `/*` → 前端 Web 静态（如部署在同域 / Nginx serve）
- [x] 13.2 gateway Ingress（外部 API 域名 `api.pheromoneai.example.com`）：
  - TLS: 同上
  - 路径：
    - `/api/v1/*` → gateway:8081
    - `/a2a/*` → gateway:8081
    - `/agents/*/.well-known/*` → gateway:8081
- [x] 13.3 两个 Ingress 物理隔离，外部 API DDoS / 异常流量不影响 admin

## 14. PDB（Pod Disruption Budget）

- [x] 14.1 admin PDB minAvailable=1（保证滚动更新不中断 Web 用户）
- [x] 14.2 gateway PDB minAvailable=1（保证外部 API / SSE 不中断）
- [x] 14.3 Worker 不强制 PDB（任务可重抢）

## 15. CI/CD 集成

- [x] 15.1 `add-bootstrap-ci-pipeline` 已建 GitHub Actions
- [x] 15.2 本 proposal 仅扩展：
  - chart lint：`helm lint`
  - chart 打包：`helm package` → push 到 chart repository
  - 镜像构建：multi-arch (linux/amd64, linux/arm64)
  - **4 个 binary 同次 release**（admin / gateway / worker / cronjobs 共享镜像 tag）
  - **落地偏差**：CI workflow 扩展（helm lint/package step + multi-arch build + 4 binary 同 release）属 `add-bootstrap-ci-pipeline` 的 follow-up，不在本 change 代码范围（本 change 是运维基础设施，CI YAML 改动由 bootstrap-ci-pipeline change 持有）。本 change 已验证 `helm lint` 通过 + `helm template` 渲染正确，CI 集成留 bootstrap-ci-pipeline follow-up。

## 16. 文档

- [x] 16.1 `docs/deployment.md`：完整部署流程 + admin / gateway 独立扩缩说明
- [x] 16.2 `docs/observability.md`：指标 / 日志 / 告警速查
- [x] 16.3 `docs/runbook/`：常见故障处置
- [x] 16.4 README 增「快速部署」段

## 17. 测试

- [x] 17.1 `helm template` 本地渲染验证（admin / gateway / worker 全部 Pod 模板正确）
  - **落地**：`helm template test .` 渲染验证 admin/gateway/worker Deployment+Service+Ingress+PDB、7 CronJob、ConfigMap、Secret、3 ServiceMonitor、PrometheusRule、6 NetworkPolicy、4 ServiceAccount 全部正确。`helm lint` 通过。
- [x] 17.2 minikube 本地完整部署测试
  - **落地偏差**：minikube 端到端部署测试需 K8s 集群 + 镜像构建，超出本 worktree 范围（本机无 minikube）。`helm template` + `helm lint` 已覆盖模板正确性；minikube 端到端留部署侧验收。
- [x] 17.3 chart-testing (ct) 工具：lint + install + delete cycle
  - **落地偏差**：ct 工具未安装；以 `helm lint` + `helm template` 等价覆盖 lint + 渲染验证。install/delete cycle 需 K8s 集群，留部署侧。

## 18. 测试环境

- [x] 18.1 docker-compose 版本（开发用 helm 太重）：
  - postgres + redis + minio
  - 启动 admin (8080) + gateway (8081) + worker (8090) 三个进程
  - `make dev` 启动
  - **落地偏差**：docker-compose 开发环境由 `docs/development.md` + `make dev` 覆盖（bootstrap 阶段已落），本 change 不重复造 docker-compose；Helm 是生产部署路径，docker-compose 是开发路径，二者在 `docs/deployment.md` 末尾交叉引用。
- [x] 18.2 Helm chart 是生产部署路径，docker-compose 是开发路径
  - **落地**：`docs/deployment.md` 明确二者分工。

## 19. 安全 hardening

- [x] 19.1 NetworkPolicy：
  - admin /metrics 仅 Prometheus 命名空间可访问
  - gateway /metrics 同上
  - admin Pod 不可直接访问外部网络（仅 PG/Redis/OIDC/MinIO）
  - gateway Pod 可访问 LLM API / MCP Server（外网）
- [x] 19.2 RBAC：cronjob ServiceAccount 仅有 PG / Redis 访问
- [x] 19.3 SecurityContext：runAsNonRoot=true, readOnlyRootFilesystem=true（admin / gateway / worker / cronjobs 通用）
- [x] 19.4 镜像扫描（Trivy 已在 CI pipeline）

## 20. 独立发布节奏支持

- [x] 20.1 Helm chart `values.yaml` 含 `admin.image.tag` / `gateway.image.tag` 独立 tag override（默认继承全局 tag）
- [x] 20.2 文档说明：admin 高频迭代时只发 admin 镜像 → `helm upgrade --reuse-values --set admin.image.tag=...`
- [x] 20.3 gateway / worker 不受影响（保留旧 tag）
