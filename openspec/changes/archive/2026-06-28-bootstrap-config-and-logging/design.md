# Design Decisions

## 配置加载选型：Viper vs Koanf

| 维度 | Viper | Koanf |
|------|:-----:|:-----:|
| 社区使用率 | 极高 | 中等 |
| 支持格式 | YAML/JSON/TOML/env/HCL | 同 |
| 热加载 | ✅ | ✅ |
| mapstructure decode | ✅ | ✅ |
| 维护活跃度 | 中（已 v1.20） | 高 |

**选 Viper v1.20**：社区使用率最高（spf13 生态，cobra 同源），团队认知成本最低。Koanf API 更现代但优势不明显，且 Viper 的 `mapstructure` 和 `cobra` 集成是事实标准。

## 配置文件分层：YAML + ENV 覆盖

```
优先级（高 → 低）:
  --config <path> 指定的文件
  PHEROMONEAI_* 环境变量
  configs/{PHEROMONEAI_ENV}.yaml
  configs/default.yaml
```

- **基础设施级**（DB 地址 / Redis URL）：YAML 配置
- **敏感凭证**（DB 密码 / API Key 主密钥 / JWT secret）：**仅 env vars 注入**，YAML 中不写明文（防止误提交）
- **业务级**（默认模型、记忆保留天数等）：进入 PG `company_config` 表（由后续 proposal 引入），不走配置文件

## 日志选型：标准库 slog vs zap/zerolog

| 维度 | slog (Go 1.21+) | zap | zerolog |
|------|:-------:|:---:|:-------:|
| 性能 | 中 | ⭐ 最高 | ⭐ 最高 |
| API 易用度 | ⭐ 简洁 | 偏复杂 | 中 |
| 标准化 | ⭐ Go 标准库 | 第三方 | 第三方 |
| 上下文集成 | ⭐ context-native | 需要桥接 | 需要桥接 |
| OTel 集成 | ⭐ 官方 bridge | 需 adapter | 需 adapter |

**选 `log/slog`（Go 1.21+ 标准库）**：
- Go 官方推荐，无依赖
- 自带 Handler 抽象，方便自定义脱敏 / 注入 trace_id
- 性能足够（pheromoneai 主要 IO 是 LLM 调用，日志吞吐不是瓶颈）
- 与 OTel 官方 bridge `go.opentelemetry.io/contrib/bridges/otelslog` 互通

## JSON 输出格式

```json
{
  "time": "2026-06-28T10:30:00.123Z",
  "level": "INFO",
  "msg": "run started",
  "run_id": "run-abc123",
  "agent_id": "agent-xyz",
  "trace_id": "abc...",
  "span_id": "def...",
  "service": "pheromoneai-worker",
  "version": "v0.1.0"
}
```

固定字段：`time`、`level`、`msg`、`service`、`version`，其他为业务上下文。

## 敏感字段脱敏

```go
// internal/logging/handler.go - 自定义 Handler wrapper
func (h *redactHandler) Handle(ctx context.Context, r slog.Record) error {
    r.Attrs(func(a slog.Attr) bool {
        key := strings.ToLower(a.Key)
        if strings.Contains(key, "password") ||
           strings.Contains(key, "secret") ||
           strings.Contains(key, "api_key") ||
           strings.Contains(key, "token") {
            a.Value = slog.StringValue("***redacted***")
        }
        return true
    })
    return h.inner.Handle(ctx, r)
}
```

理由：开发者可能误把整个 config 结构打到日志里（如 `slog.Info("config loaded", "config", cfg)`），脱敏层兜底防止 API Key 泄露。

## 全局 logger vs 依赖注入

pheromoneai 中：
- **slog 全局 logger** 通过 `logging.L()` 提供（背景日志、init 期）
- **context-scoped logger** 通过 `logging.FromContext(ctx)` 取（请求/run 级别，自动带 trace_id）

业务代码优先用 context logger，避免硬编码全局变量；只有 init 期和无 context 的 goroutine 用 `logging.L()`。

## 配置校验时机

- **启动期严格校验**：缺关键字段直接 exit(2)，禁止"裸跑"——这是生产级要求
- **不做运行时热校验**：配置中途变更需重启进程，避免 race condition

## Component 标识

每个 binary 启动时显式传入 `component` 名（"gateway" / "worker"），用途：
1. 写入日志 `service` 字段，便于 Loki 按服务过滤
2. Prometheus metrics 的 `service` label
3. 配置校验时按 component 加载不同的必填字段集（如 Worker 需要 `worker.concurrency`，Gateway 不需要）

## Trace Context 预留

`slog.Handler` wrapper 从 `context.Context` 提取 `trace_id` / `span_id`：
- v0.1：手动通过 `context.WithValue` 设置（如 Gateway 进入时生成 trace_id）
- v0.x：接入 OpenTelemetry，自动通过 `otelslog` bridge 提取

```go
func InjectTraceContext(ctx context.Context, traceID, spanID string) context.Context {
    return context.WithValue(ctx, traceCtxKey{}, traceCtx{TraceID: traceID, SpanID: spanID})
}
```

## 不引入的复杂度

| 工具 | 暂不引入原因 |
|------|-------------|
| 配置热加载 | v0.1 不需要，重启生效更可控 |
| Consul/etcd 远程配置 | 单仓部署用 K8s ConfigMap 已够 |
| `urfave/cli` 或 `cobra` | 仅两个 flag，flag 标准库够用 |
| `log` 全局兼容层 | slog 是新标准，老代码直接用 slog |
