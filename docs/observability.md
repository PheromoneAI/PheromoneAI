# Observability

pheromoneai 的可观测性三支柱：**指标（Prometheus + Grafana）**、**日志（Loki + Promtail）**、**告警（AlertManager）**。本文件是速查；部署细节见 [deployment.md](deployment.md)，故障处置见 [runbook/](runbook/)。

## 指标

### /metrics 端点

| 进程 | 端口 | 路径 | 鉴权 |
|------|:----:|------|:----:|
| admin | 8080 | `/metrics` | 不鉴权（NetworkPolicy 限制 Prometheus 命名空间） |
| gateway | 8081 | `/metrics` | 同上 |
| worker | 8090 | `/metrics` | 同上 |
| cronjobs | — | — | 无端点，push 到 Pushgateway |

admin / gateway 的 `/metrics` 与业务 API 同端口（同进程 HTTP server，简化部署）；worker 在独立 8090（与 /health 同 mux）。三个端点均不鉴权，靠 NetworkPolicy 限制仅 Prometheus 命名空间可访问。

### 指标清单（按 proposal）

| 子系统 | 指标 | 说明 |
|--------|------|------|
| http（middleware） | `http_requests_total{instance,method,path,status}` | admin/gateway 请求计数 |
| http | `http_request_duration_seconds{instance,method,path}` | 请求耗时 |
| worker | `worker_tasks_completed_total{status}` | 任务完成计数 |
| worker | `worker_tasks_duration_seconds` | 任务耗时 |
| worker | `worker_concurrency_in_use` | 在飞任务数 |
| worker | `worker_heartbeat_timestamp` | 心跳时间戳（Unix 秒） |
| worker | `llm_tokens_total{model_provider,type}` | LLM token 用量 |
| worker | `llm_request_duration_seconds{model_provider}` | LLM 请求耗时 |
| worker | `llm_errors_total{model_provider,error_class}` | LLM 错误计数 |
| worker | `cancel_via_stream_total` / `cancel_via_heartbeat_total` | cancel 通道计数 |
| streambridge | `streambridge_publish_total{event_type}` / `publish_latency_seconds` / `subscribe_active` / `buffer_size` / `redis_disconnected_seconds_total` | 事件管道 |
| a2a | `a2a_tasks_total{caller_agent,target_agent,wait_mode,status}` / `a2a_task_duration_seconds` / `a2a_call_latency_seconds` / `a2a_discover_calls_total` / `a2a_session_active` | A2A 协议 |
| eval | `eval_runs_total{agent_id,status}` / `eval_test_cases_total{agent_id,status}` / `eval_assertions_total{type,status}` / `eval_judge_latency_seconds{type}` / `eval_run_duration_seconds{agent_id}` | 评估 |
| memory | 6 指标（提取/检索/注入） | 跨会话记忆 |
| ratelimit | `agent_quota_breach_total{agent_id,dimension}` / `tokens_used{agent_id,window}` / `rpm_current{agent_id}` / `check_duration_seconds` / `redis_errors_total{operation}` | 配额限流 |
| callback | `callback_received_total{mcp_server,tool_name,outcome}` / `callback_invalid_total{reason}` / `callback_duplicate_total` / `inject_run_latency_seconds{mcp_server}` | 异步回调 |
| cancel | `cancel_received_total{source}` | cancel 入口（gateway/admin） |
| runtime | `go_goroutines` / `go_memstats_*` / `process_*` | Go runtime + process（三进程均启用） |

> **高基数标签已排除**：worker / cancel / http 指标按设计不含 `agent_id` / `run_id`（会爆基数）。仅 eval / quota / a2a 指标可按 agent 切片。Grafana agent-detail dashboard 据此设计。

### instance label

同名指标（如 `http_requests_total`）在 admin + gateway 都暴露，靠 `instance` label（`admin` / `gateway`）区分。Grafana overview dashboard 按 `instance` 切片对比流量。

### ServiceMonitor

Helm chart 渲染 3 个 ServiceMonitor（admin/gateway/worker 各一），间隔 30s，由 kube-prometheus-stack 自动发现。`prometheus.serviceMonitor.additionalLabels` 可加 `release` label 适配 stack selector。

### Pushgateway（cronjobs）

cronjob 是短任务，Prometheus 抓取窗口可能错过。cronjobs 在退出前调 `metrics.PushToGateway(ctx, url, jobName, instance, reg)` 把指标 push 到 Pushgateway。`metrics.pushgateway_url` 在 ConfigMap 设 `http://pheromoneai-pushgateway:9091`（K8s）；开发态空值跳过 push。push 失败仅 WARN，不影响任务退出码。

## 日志（Loki + Promtail）

### slog JSON 输出

所有进程用 slog JSON handler 写 stdout（bootstrap-config-and-logging 落地）。每条日志含 `instance`（admin/gateway/worker/cronjob）、`request_id`、`trace_id`（v0.2 接 OpenTelemetry）等字段。

### Promtail 采集

Promtail DaemonSet（用户 K8s 集群自带，本 chart 不部署）自动采集容器 stdout，转发到 Loki。

### Loki labels

| label | 来源 |
|-------|------|
| `namespace` | K8s 自动 |
| `pod` | K8s 自动 |
| `container` | K8s 自动 |
| `app` | `pheromoneai`（Pod labels，`_helpers.tpl` 统一） |
| `component` | `admin` / `gateway` / `worker` / `cronjob`（Pod labels） |

LogQL 示例：

```logql
# admin 5xx 错误
{app="pheromoneai", component="admin"} |= `"level":"error"`

# worker 心跳失败
{app="pheromoneai", component="worker"} |= "heartbeat"

# 某次 run 的全链路（按 request_id 串联）
{app="pheromoneai"} |= "01HBXC..."
```

## Grafana Dashboard

4 个 dashboard JSON 在 `deploy/grafana/dashboards/`：

| Dashboard | 文件 | 受众 |
|-----------|------|------|
| overview | `pheromoneai-overview.json` | SRE / 运维（admin vs gateway 流量对比） |
| agent-detail | `pheromoneai-agent-detail.json` | Agent Admin（按 agent_id 切片） |
| eval | `pheromoneai-eval.json` | Team Owner（每日 pass_rate / Token） |
| quota | `pheromoneai-quota.json` | Team Admin（按 Agent / dimension） |

### 挂载方式

**方式 A（ConfigMap + Grafana sidecar）**：把 dashboard JSON 打成 ConfigMap，Grafana dashboard sidecar 自动发现导入（kube-prometheus-stack 内置）：

```bash
kubectl create configmap pheromoneai-dashboards \
  --from-file=deploy/grafana/dashboards/ \
  -n monitoring
kubectl label configmap pheromoneai-dashboards grafana_dashboard=1 -n monitoring
```

**方式 B（手工导入）**：Grafana UI → Dashboards → Import → 上传 JSON 文件。

## 告警（AlertManager）

告警规则在 `deploy/prometheus/rules/pheromoneai-alerts.yaml`（Helm chart 的 `templates/prometheusrule.yaml` 渲染为 PrometheusRule CRD，kube-prometheus-stack 自动加载）。

### 严重级别

| 级别 | 响应时间 | 渠道 |
|------|---------|------|
| P1 | < 5 分钟 | 电话 / 飞书 @所有 |
| P2 | < 1 小时 | 飞书 / 邮件 |
| P3 | < 1 工作日 | 邮件 |

### 告警清单

| 告警 | 级别 | 触发条件 |
|------|:----:|---------|
| WorkerHeartbeatLag | P1 | `time() - worker_heartbeat_timestamp > 60` 持续 2m |
| RedisDisconnected | P1 | `increase(streambridge_redis_disconnected_seconds_total[5m]) > 60` 持续 1m |
| AdminUnhealthy | P1 | `probe_success{job="admin-readiness"} == 0` 持续 2m |
| GatewayUnhealthy | P1 | `probe_success{job="gateway-readiness"} == 0` 持续 2m |
| CronjobFailure | P2 | `last_schedule_time - last_successful_time > 7200` |
| QuotaBreachStorm | P2 | `sum(rate(agent_quota_breach_total[5m])) > 10` |
| LLMErrorRateHigh | P2 | `errors / output_tokens > 0.05` 持续 5m |
| A2ATimeoutSpike | P2 | `sum(rate(a2a_tasks_total{status="timeout"}[5m])) > 5` |
| EvalRunFailureRate | P3 | `failed / total > 0.3`（15m） |

### 通知路由

通知路由（飞书 / 邮件 / Slack webhook）由部署侧 AlertManager 配置管理（本 chart non-goal）。建议按 `severity` label 路由：P1 → 飞书 @所有 + 电话；P2 → 飞书群 + 邮件；P3 → 邮件。

## 速查

| 我想看… | 去哪 |
|---------|------|
| 整体流量 / 错误率 | Grafana overview dashboard |
| 某 Agent 的 run / token / cancel | Grafana agent-detail dashboard（`$agent_id` 变量） |
| 评估 pass_rate | Grafana eval dashboard |
| 配额触发 | Grafana quota dashboard |
| 某次 run 的日志 | Loki `{app="pheromoneai"} |= "<request_id>"` |
| 当前告警 | Alertmanager UI |
| Prometheus 原始指标 | Prometheus UI `/targets` + `/alerts` |
