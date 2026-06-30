# Spec Delta: worker-eino

## ADDED Requirements

### Requirement: /metrics 端点装配

系统 SHALL 在 Worker 独立 HTTP server（默认 8090）注册 promhttp 处理器暴露 `/metrics` 端点，所有前述 proposal 定义的指标在此端点统一暴露。

#### Scenario: 端点路径

- **WHEN** Worker 启动
- **THEN** 在 `:8090/metrics` 提供 `promhttp.HandlerFor(metrics.DefaultRegistry, promhttp.HandlerOpts{})`
- **AND** 与 `/health` 共享 HTTP server

#### Scenario: 指标内容

- **WHEN** Prometheus scrape `/metrics`
- **THEN** 返回包含 Worker 指标：
  - worker_tasks_completed_total
  - worker_tasks_duration_seconds
  - worker_concurrency_in_use
  - worker_heartbeat_timestamp
  - llm_tokens_total
  - llm_request_duration_seconds
  - llm_errors_total
  - streambridge_*（Publisher）
  - memory_*（如 memory subsystem 在 Worker 内运行）
  - cancel_via_*（如 cancel handler 在 Worker 内）

#### Scenario: 不鉴权

- **WHEN** 任何 source 访问 :8090/metrics
- **THEN** SHALL NOT 要求 JWT / Bearer
- **AND** 通过 NetworkPolicy 限制仅 Prometheus 命名空间可访问
