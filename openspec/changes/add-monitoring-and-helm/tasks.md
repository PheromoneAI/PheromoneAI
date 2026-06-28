# Tasks

## 1. 指标注册中心

- [ ] 1.1 `internal/metrics/registry.go`：
  - 创建 `var DefaultRegistry = prometheus.NewRegistry()`
  - 提供 helper 注册各类指标：
    - `NewCounter(name, help, labels...)`
    - `NewHistogram(name, help, buckets, labels...)`
    - `NewGauge(name, help, labels...)`
  - 所有前述 proposal 定义的指标统一在此注册
- [ ] 1.2 启动期分包注册：每个包提供 `RegisterMetrics(reg *prometheus.Registry)`，main 启动调用
- [ ] 1.3 标准 Go runtime 指标（goroutines / heap / GC）自动启用

## 2. /metrics 端点

- [ ] 2.1 admin main：在 HTTP :8080 提供 `/metrics`（promhttp.HandlerFor），与业务 API 同端口
- [ ] 2.2 gateway main：在 HTTP :8081 提供 `/metrics`（同上）
- [ ] 2.3 worker main：在独立 HTTP :8090 提供 `/metrics`（与 /health 同 server）
- [ ] 2.4 端点不鉴权（K8s NetworkPolicy 限制内部访问）

## 3. Pushgateway 集成（CronJobs）

- [ ] 3.1 `internal/metrics/pushgateway.go`：
```go
func PushToGateway(ctx, baseURL, jobName, instance string, reg *prometheus.Registry) error
```
- [ ] 3.2 cronjobs main 在退出前调用 push
- [ ] 3.3 配置 `metrics.pushgateway_url`（默认 `http://pushgateway:9091`）
- [ ] 3.4 push 失败 → WARN 日志，不影响任务退出码

## 4. Loki 日志采集（无代码）

- [ ] 4.1 slog 已输出 JSON 到 stdout（bootstrap-config-and-logging）
- [ ] 4.2 K8s 部署 Promtail DaemonSet 自动采集容器 stdout
- [ ] 4.3 Loki labels：`namespace`, `pod`, `container`, `app=agentmesh`, `component=admin|gateway|worker|cronjob`

## 5. Grafana Dashboard

- [ ] 5.1 `deploy/grafana/dashboards/`：
  - `agentmesh-overview.json` — 总览（admin / gateway 请求量分桶 / 错误率 / Worker 状态 / Redis 健康）
  - `agentmesh-agent-detail.json` — 单 Agent 详情（按 agent_id 切片）
  - `agentmesh-eval.json` — 评估面板（每日 pass_rate / Token 用量）
  - `agentmesh-quota.json` — 配额（按 Team / Agent / caller）
- [ ] 5.2 每个 JSON 含 5-10 个 panel
- [ ] 5.3 overview Dashboard 含 admin vs gateway 流量对比图（按 `instance` label 切片）
- [ ] 5.4 通过 ConfigMap 挂载到 Grafana（或手工导入）

## 6. AlertManager 规则

- [ ] 6.1 `deploy/prometheus/rules/agentmesh-alerts.yaml`：
```yaml
groups:
  - name: agentmesh
    rules:
      - alert: WorkerHeartbeatLag
        expr: time() - worker_heartbeat_timestamp > 60
        for: 2m
        annotations:
          summary: "Worker 心跳超过 60s 未更新"
        labels:
          severity: P1

      - alert: RedisDisconnected
        expr: increase(streambridge_redis_disconnected_seconds_total[5m]) > 60
        for: 1m
        labels:
          severity: P1

      - alert: AdminUnhealthy
        expr: probe_success{job="admin-readiness"} == 0
        for: 2m
        labels:
          severity: P1

      - alert: GatewayUnhealthy
        expr: probe_success{job="gateway-readiness"} == 0
        for: 2m
        labels:
          severity: P1

      - alert: CronjobFailure
        expr: kube_cronjob_status_last_schedule_time - kube_cronjob_status_last_successful_time > 7200
        labels:
          severity: P2

      - alert: QuotaBreachStorm
        expr: sum(rate(agent_quota_breach_total[5m])) > 10
        labels:
          severity: P2

      - alert: LLMErrorRateHigh
        expr: sum(rate(llm_errors_total[5m])) / sum(rate(llm_tokens_total{type="output"}[5m])) > 0.05
        for: 5m
        labels:
          severity: P2

      - alert: A2ATimeoutSpike
        expr: sum(rate(a2a_tasks_total{status="timeout"}[5m])) > 5
        labels:
          severity: P2

      - alert: EvalRunFailureRate
        expr: sum(rate(eval_runs_total{status="failed"}[15m])) / sum(rate(eval_runs_total[15m])) > 0.3
        labels:
          severity: P3
```
- [ ] 6.2 通知路由：飞书 / 邮件 / Slack（AlertManager 配置由部署侧管）

## 7. Helm Chart 结构

- [ ] 7.1 `deploy/helm/agentmesh/`：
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
- [ ] 7.2 依赖 charts.yaml：
  - postgresql (bitnami) v15
  - redis (bitnami) v7
  - minio v2
  - prometheus-pushgateway
- [ ] 7.3 admin / gateway 模板高度相似，可共享 helpers（`_helpers.tpl`）减少重复

## 8. values.yaml

- [ ] 8.1 关键配置项：
```yaml
image:
  repository: agentmesh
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
    host: agentmesh.example.com    # B 端 Web 入口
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
    host: api.agentmesh.example.com   # 外部 API 入口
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
    database: agentmesh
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

- [ ] 9.1 `templates/configmap.yaml`：渲染 `config.yaml`
- [ ] 9.2 包含所有 proposal 累计的配置段（http.admin / http.gateway, stream_bridge, memory, ratelimit, eval, cronjobs, worker...）

## 10. secret.yaml

- [ ] 10.1 `templates/secret.yaml`：
- [ ] 10.2 由 helm install 时 `--set secrets.jwt_secret=...` 或 sealed-secrets 注入
- [ ] 10.3 不在 values.yaml 提交明文，文档说明
- [ ] 10.4 admin / gateway / worker 共享同一份 Secret（同一份 JWT_SECRET / ENCRYPTION_KEY）

## 11. ServiceMonitor

- [ ] 11.1 `templates/servicemonitor.yaml`：
  - admin 抓 :8080/metrics
  - gateway 抓 :8081/metrics
  - Worker 抓 :8090/metrics
- [ ] 11.2 间隔 30s
- [ ] 11.3 每个 target 单独的 ServiceMonitor 资源（便于按 instance 分桶）

## 12. PrometheusRule

- [ ] 12.1 `templates/prometheusrule.yaml`：渲染上面的告警规则
- [ ] 12.2 由 kube-prometheus-stack 自动加载

## 13. Ingress + TLS

- [ ] 13.1 admin Ingress（B 端 Web 域名 `agentmesh.example.com`）：
  - TLS: cert-manager Let's Encrypt
  - 路径：
    - `/api/*` → admin:8080
    - `/share/*` → admin:8080（评估分享报告，无 ProLayout 独立页）
    - `/*` → 前端 Web 静态（如部署在同域 / Nginx serve）
- [ ] 13.2 gateway Ingress（外部 API 域名 `api.agentmesh.example.com`）：
  - TLS: 同上
  - 路径：
    - `/api/v1/*` → gateway:8081
    - `/a2a/*` → gateway:8081
    - `/agents/*/.well-known/*` → gateway:8081
- [ ] 13.3 两个 Ingress 物理隔离，外部 API DDoS / 异常流量不影响 admin

## 14. PDB（Pod Disruption Budget）

- [ ] 14.1 admin PDB minAvailable=1（保证滚动更新不中断 Web 用户）
- [ ] 14.2 gateway PDB minAvailable=1（保证外部 API / SSE 不中断）
- [ ] 14.3 Worker 不强制 PDB（任务可重抢）

## 15. CI/CD 集成

- [ ] 15.1 `add-bootstrap-ci-pipeline` 已建 GitHub Actions
- [ ] 15.2 本 proposal 仅扩展：
  - chart lint：`helm lint`
  - chart 打包：`helm package` → push 到 chart repository
  - 镜像构建：multi-arch (linux/amd64, linux/arm64)
  - **4 个 binary 同次 release**（admin / gateway / worker / cronjobs 共享镜像 tag）

## 16. 文档

- [ ] 16.1 `docs/deployment.md`：完整部署流程 + admin / gateway 独立扩缩说明
- [ ] 16.2 `docs/observability.md`：指标 / 日志 / 告警速查
- [ ] 16.3 `docs/runbook/`：常见故障处置
- [ ] 16.4 README 增「快速部署」段

## 17. 测试

- [ ] 17.1 `helm template` 本地渲染验证（admin / gateway / worker 全部 Pod 模板正确）
- [ ] 17.2 minikube 本地完整部署测试
- [ ] 17.3 chart-testing (ct) 工具：lint + install + delete cycle

## 18. 测试环境

- [ ] 18.1 docker-compose 版本（开发用 helm 太重）：
  - postgres + redis + minio
  - 启动 admin (8080) + gateway (8081) + worker (8090) 三个进程
  - `make dev` 启动
- [ ] 18.2 Helm chart 是生产部署路径，docker-compose 是开发路径

## 19. 安全 hardening

- [ ] 19.1 NetworkPolicy：
  - admin /metrics 仅 Prometheus 命名空间可访问
  - gateway /metrics 同上
  - admin Pod 不可直接访问外部网络（仅 PG/Redis/OIDC/MinIO）
  - gateway Pod 可访问 LLM API / MCP Server（外网）
- [ ] 19.2 RBAC：cronjob ServiceAccount 仅有 PG / Redis 访问
- [ ] 19.3 SecurityContext：runAsNonRoot=true, readOnlyRootFilesystem=true（admin / gateway / worker / cronjobs 通用）
- [ ] 19.4 镜像扫描（Trivy 已在 CI pipeline）

## 20. 独立发布节奏支持

- [ ] 20.1 Helm chart `values.yaml` 含 `admin.image.tag` / `gateway.image.tag` 独立 tag override（默认继承全局 tag）
- [ ] 20.2 文档说明：admin 高频迭代时只发 admin 镜像 → `helm upgrade --reuse-values --set admin.image.tag=...`
- [ ] 20.3 gateway / worker 不受影响（保留旧 tag）
