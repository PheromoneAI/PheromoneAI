# Spec Delta: redis-streambridge

## ADDED Requirements

### Requirement: admin 与 gateway 同进程 /metrics 端点

系统 SHALL 在 admin（:8080）和 gateway（:8081）两个进程的同 HTTP server 内提供 `/metrics` 路径，由 promhttp 处理，暴露各自侧的指标。

#### Scenario: admin 端点

- **WHEN** admin 启动
- **THEN** `:8080/metrics` 路由注册 `promhttp.HandlerFor(metrics.DefaultRegistry, ...)`
- **AND** 不经过 JWT 中间件
- **AND** 返回 admin 侧指标：
  - http_requests_total{instance="admin", ...}
  - http_request_duration_seconds{instance="admin", ...}
  - streambridge_subscribe_active（sandbox / join SSE 在 admin）
  - agent_quota_*（仅 admin 端 quota CRUD，不含中间件触发）
  - 标准 Go runtime 指标

#### Scenario: gateway 端点

- **WHEN** gateway 启动
- **THEN** `:8081/metrics` 路由注册同上
- **AND** 返回 gateway 侧指标：
  - http_requests_total{instance="gateway", ...}
  - streambridge_subscribe_active（外部 SSE 在 gateway）
  - agent_quota_breach_total / agent_quota_tokens_used / agent_quota_rpm_current（QuotaMiddleware）
  - cancel_received_total / cancel_via_stream_total / cancel_via_heartbeat_total
  - callback_received_total / callback_invalid_total / callback_duplicate_total / inject_run_latency_seconds
  - a2a_tasks_total / a2a_discover_calls_total / a2a_session_active
  - 标准 Go runtime 指标

#### Scenario: 路径不鉴权

- **WHEN** Prometheus / 任意 source 访问任一 /metrics
- **THEN** SHALL NOT 经过 JWT 中间件
- **AND** SHALL NOT 经过 Authenticator
- **AND** 通过 NetworkPolicy 限制访问 source（仅 Prometheus）

#### Scenario: instance label 区分

- **GIVEN** 同名 metric（如 `http_requests_total`）在两个进程都暴露
- **THEN** label `instance` 区分（admin / gateway）
- **AND** Prometheus / Grafana 通过 label 聚合或切片

### Requirement: CronJob Pushgateway 集成

系统 SHALL 在 cronjobs 退出前推送指标到 Pushgateway，避免 Prometheus 错过短任务 scrape 窗口。

#### Scenario: push 入口

- **WHEN** cronjob 任务完成
- **THEN** 调用 `metrics.PushToGateway(ctx, pushgatewayURL, jobName, instance, registry)`
- **AND** jobName = task 名（如 `worker_heartbeat_timeout`）
- **AND** instance = K8s Pod 名或随机 UUID

#### Scenario: push 失败容忍

- **WHEN** Pushgateway 不可达
- **THEN** `slog.Warn("pushgateway_push_failed", err)`
- **AND** 不影响任务退出码（任务本身成功 → exit 0）

#### Scenario: 配置

- **WHEN** `config.metrics.pushgateway_url` 留空
- **THEN** Cronjob 不 push（开发期 / 简化部署）
- **AND** Prometheus 抓取窗口仍可能采集到（任务跑数十秒时）
