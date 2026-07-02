# Change: 监控告警与 K8s Helm Chart

## Why

所有前述 proposal 都定义了 Prometheus 指标（5-6 个/proposal），但缺：

1. 指标真正暴露到 `/metrics` 端点的统一实现（promhttp）
2. Prometheus 抓取配置 / ServiceMonitor
3. Grafana Dashboard JSON
4. AlertManager 告警规则
5. Loki 日志采集
6. K8s Helm Chart（**admin / Gateway / Worker / CronJobs** / Pushgateway / Postgres / Redis / MinIO 一键部署）

本 proposal 把它们一次性补齐，作为 v0.1 上线的运维基础设施。

完成后 pheromoneai 可一键 `helm install pheromoneai` 完整部署。

## What Changes

- 新增 `internal/metrics` 包：
  - 集中注册所有前述 proposal 定义的 Prometheus 指标（公共 registry）
  - 提供 `WrapPushgateway(jobName, registry)` 供 cronjobs push 用
- 新增 `/metrics` 端点（**admin 8080、gateway 8081、worker 8090**，独立端口）
- 新增 Loki/Promtail 集成：slog JSON 输出 → Promtail 自动采集（label `component ∈ {admin, gateway, worker, cronjob}`）
- 新增 Grafana Dashboard JSON 文件（pheromoneai-overview, pheromoneai-agent-detail, pheromoneai-eval, pheromoneai-quota）
- 新增 AlertManager 规则（pheromoneai-alerts.yaml）：
  - Worker 心跳 lag
  - Redis 不可达比例
  - CronJob 连续失败
  - 软限触发暴增
  - LLM 错误率高
  - admin / gateway 健康端点失败
- 新增 Helm Chart `deploy/helm/pheromoneai/`：
  - **admin Deployment + Service + Ingress**（B 端 Web 域名，如 `pheromoneai.example.com`）
  - **gateway Deployment + Service + Ingress**（外部 API 域名，如 `api.pheromoneai.example.com`）
  - Worker Deployment + Service（仅 metrics）
  - CronJobs 7 个
  - Postgres / Redis / MinIO（v0.1 自带 chart 依赖，v0.2 可拆为生产数据库）
  - ConfigMap（config.yaml）
  - Secret 模板（JWT_SECRET / MODEL_ENCRYPTION_KEY / AGENT_SK_ENCRYPTION_KEY / OIDC 等）
  - ServiceMonitor + PrometheusRule（kube-prometheus-stack 兼容）
  - **PDB / 独立 HPA / 独立资源配额** —— admin 与 gateway 完全独立扩缩 + 独立发布节奏

## Impact

- 影响 spec：
  - `worker-eino` ADDED Requirements（/metrics 端点 promhttp）
  - `redis-streambridge` ADDED Requirements（同上，admin + gateway 各暴露 /metrics）
  - `web-frontend` ADDED Requirements（运维监控页面占位，由 Grafana 接管，不在 Web 实现）
- 影响代码：
  - 新建 `internal/metrics/{registry,pushgateway}.go`
  - 新建 `deploy/helm/pheromoneai/` 完整目录（含 admin + gateway 独立 Deployment）
  - 新建 `deploy/grafana/dashboards/*.json`
  - 新建 `deploy/prometheus/rules/pheromoneai-alerts.yaml`
  - 修改 `cmd/{admin,gateway,worker,cronjobs}/main.go`：注册 /metrics 端点

## Dependencies

- 所有前述 proposal（指标定义来自它们）
- 外部依赖（用户环境）：
  - kube-prometheus-stack（CRD：ServiceMonitor、PrometheusRule）
  - Loki + Promtail（已有 K8s 集群）
  - Grafana（可选，dashboard JSON 可导入）

## Non-goals

- 不实现 Prometheus / Grafana / Loki 自身部署（用户自带）
- 不实现"完整 SaaS 部署脚本"（v0.2 视情况）
- 不实现"自定义告警渠道接入"（飞书 / 钉钉 webhook 由 AlertManager 配置）
- 不实现"指标后台 UI"（用 Grafana）
- 不实现"日志全文搜索 UI"（用 Loki / Grafana）
- 不实现"K8s 自动伸缩 HPA"（v0.2 视负载，预留 admin / gateway 独立 HPA 模板）
- 不实现"金丝雀发布 / Argo Rollouts"（v0.2）
- 不实现"分布式追踪 OpenTelemetry"（v0.2，spec 已留 trace_id 字段）
