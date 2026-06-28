# D14. 监控与日志

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 14.1 监控体系

```
┌─────────────────────────────────────────────────────┐
│                  Grafana (仪表盘)                     │
│                                                       │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐           │
│  │ Gateway  │  │ Worker   │  │ 业务指标  │           │
│  │ 仪表盘    │  │ 仪表盘    │  │ 仪表盘    │           │
│  └──────────┘  └──────────┘  └──────────┘           │
└──────────────────────┬──────────────────────────────┘
                       │
              ┌────────▼────────┐
              │   Prometheus     │
              │   (指标采集)      │
              └────────┬────────┘
                       │
         ┌─────────────┼─────────────┐
         ▼             ▼             ▼
    Gateway Pod   Worker Pod    PostgreSQL
    /metrics      /metrics      Exporter
```

## 14.2 指标

### Gateway

| 指标 | 类型 | 说明 |
|------|------|------|
| `http_requests_total` | Counter | 按 method + path + status |
| `http_request_duration_seconds` | Histogram | P50/P95/P99 |
| `runs_created_total` | Counter | 按 agent_id |
| `sse_connections_active` | Gauge | 当前 SSE 连接数 |

### Worker

| 指标 | 类型 | 说明 |
|------|------|------|
| `worker_tasks_completed_total` | Counter | 按 agent_id + status |
| `worker_tasks_duration_seconds` | Histogram | 任务执行时长 |
| `worker_concurrency_in_use` | Gauge | 当前并发数 |
| `worker_heartbeat_timestamp` | Gauge | 最后心跳时间 |
| `llm_tokens_total` | Counter | 按 model + agent_id |
| `llm_request_duration_seconds` | Histogram | LLM 调用延迟 |
| `llm_errors_total` | Counter | LLM 调用失败次数 |

## 14.3 日志

### 日志级别与内容

```go
// 使用 Go 标准库 slog
slog.Info("run started", "run_id", run.ID, "agent_id", run.AssistantID)
slog.Warn("run timeout", "run_id", run.ID, "duration", d)
slog.Error("llm call failed", "model", model, "error", err)
```

### 日志收集

```
Worker Pod ──stdout──► containerd ──► Loki ──► Grafana
Gateway Pod ─stdout──► containerd ──► Loki ──► Grafana
```

## 14.4 Agent 调用日志（业务级）

用户可在 Agent 详情页的「日志」Tab 中查看：

```
┌────────────────────────────────────────────┐
│ Agent: 翻译官  日志                          │
│                                            │
│ 时间范围: [最近7天 ▼]  状态: [全部 ▼]        │
│ ────────────────────────────────────────── │
│ 06-27 14:23  run-xxx  ✅ 成功  2.3s  142t  │
│ 06-27 14:20  run-xxx  ✅ 成功  1.8s  98t   │
│ 06-27 14:15  run-xxx  ❌ 错误  5.1s  0t    │
│ 06-27 13:58  run-xxx  ⏸ 取消  1.2s  45t   │
│ ...                                        │
└────────────────────────────────────────────┘
```

数据来源：`runs` 表 + `run_events` 表。

## 14.5 告警

| 告警规则 | 条件 | 级别 |
|----------|------|------|
| Worker 心跳超时 | 30s 无心跳 | P1 |
| PENDING 任务堆积 | >100 个超过 1min | P2 |
| LLM 错误率过高 | >10% 最近 5min | P2 |
| Gateway 5xx 率 | >5% | P1 |
| Worker Pod 全部不可用 | >60s | P0 |
