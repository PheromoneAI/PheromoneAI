# Design Decisions

## HTTP 框架：Gin vs Echo vs Chi vs Fiber

| 维度 | Gin | Echo | Chi | Fiber |
|------|:---:|:----:|:---:|:-----:|
| 性能 | ⭐ 高 | ⭐ 高 | 中 | ⭐ 最高（fasthttp） |
| 标准 net/http 兼容 | ✅ | ✅ | ✅ | ❌（fasthttp） |
| 社区使用率 | ⭐ 最高 | 高 | 中 | 高 |
| 中间件生态 | ⭐ 丰富 | 丰富 | 较少 | 中 |
| Context API | ⭐ 直观 | 直观 | 标准库 | 类似 Gin |
| SSE 支持 | ✅ | ✅ | ✅ | ⚠️ fasthttp 有坑 |
| OTel 集成 | ⭐ 官方 | ⭐ 官方 | ✅ | 第三方 |

**选 Gin v1.10**：
- 社区使用率最高（招聘市场友好）
- SSE 实现没坑（pheromoneai 大量用 SSE，Fiber 因 fasthttp 在 SSE 长连接上有兼容性问题）
- 与 net/http 完全兼容，方便接入 OTel `otelgin`
- API 简洁，团队上手成本低

## 不选择 Fiber 的关键原因

Fiber 用 fasthttp 不兼容标准 `net/http`，意味着：
- `httptest` 不能直接用
- 大量基于 `net/http.Handler` 的中间件无法复用
- HTTP/2、SSE 等高级特性的支持落后
- pheromoneai 性能瓶颈在 LLM 调用（秒级），HTTP 框架性能差异（微秒级）可忽略

## 中间件链顺序

```
请求 →
  1. RequestID（最早注入，所有日志/错误响应都要带）
  2. Logging（记录 in，最后 out）
  3. Metrics（记录指标）
  4. CORS（preflight 提前拦截）
  5. Recover（兜底所有 panic）
  6. BodyLimit（防止超大 payload）
  → 业务路由
  → 各自的鉴权 / 业务中间件（JWT / RBAC / 配额）
```

**关键**：Recover 在 Logging 之后，便于日志记录 panic；CORS 在 Logging 之后，preflight 也产生日志（便于排查 CORS 问题）。

## 统一错误响应 schema

```json
{
  "error": "agent_not_found",
  "message": "Agent 'rewriter' not found in team 'content-team'",
  "details": {
    "agent_name": "rewriter",
    "team_id": "team-abc"
  },
  "trace_id": "abc-123-def"
}
```

- `error` 是机器可读 code（snake_case），由业务模块定义命名空间
- `message` 是人类可读描述（中英文可选）
- `details` 是可选上下文，业务自定义
- `trace_id` 自动注入，便于追溯日志

**禁止**：错误消息中暴露内部 stack、SQL 错误原文、敏感字段。所有这些必须脱敏后再返回。

## HTTP server 超时设置

| 字段 | 默认值 | 理由 |
|------|--------|------|
| ReadTimeout | 30s | 防止慢客户端拖延 |
| WriteTimeout | 30s | 普通响应超时 |
| IdleTimeout | 120s | keep-alive 连接保留 |
| ShutdownTimeout | 30s | graceful 等待上限 |
| MaxHeaderBytes | 1MB | header 上限 |
| MaxBodyBytes | 10MB | 防止超大 body（IM 文件上传走独立路径） |

**注意**：SSE 端点要绕开 `WriteTimeout`（长连接），由各自 handler 自行管理 ctx 超时。

## CORS 配置

| 环境 | AllowedOrigins |
|------|---------------|
| development | `["http://localhost:5173", "http://localhost:3000"]` |
| staging | `["https://staging.pheromoneai.example.com"]` |
| production | `["https://pheromoneai.example.com"]` |

**生产 SHALL NOT 含 `*`**，由 Validate 强制（避免凭证泄露风险）。

## 不引入 gin-contrib/cors 的理由

`gin-contrib/cors` 是常用 CORS 中间件，但：
- 自行实现 50 行内可完成，依赖减少
- 自行实现可直接读 pheromoneai 配置结构，无需 adapter
- 减少传递依赖

## TrustedProxies 配置

Gin 默认信任所有 proxy 的 X-Forwarded-For，可能被伪造客户端 IP。**SHALL 显式配置 TrustedProxies = K8s 节点 CIDR / Ingress 内网 IP**，对外不暴露真实 server。

## RequestID 与 W3C Trace Context

每个请求生成 UUID v4 作为 RequestID，同时尝试解析 `traceparent` 头（W3C 标准），有效则提取 trace_id 注入 logging context：

```
traceparent: 00-{trace_id}-{span_id}-{flags}
```

- v0.1：手动注入，对接 OTel 后由 `otelgin` 自动接管
- 即使没有 OTel，trace_id 也能在日志中串联整条调用链

## 健康检查双探针

| 端点 | 用途 | 检查内容 |
|------|------|---------|
| `/health` | Liveness（K8s 判断是否重启） | 仅返回 200，不查依赖 |
| `/ready` | Readiness（K8s 判断是否接流量） | Ping PG + Redis |

理由：依赖暂时不可达不应触发重启（restart 也救不了），而是不接流量、等恢复。

## metrics 端点保护

`/metrics` 暴露在内部端口（与业务端口同一个 mux 但只通过内网访问，由 K8s Service 或 NetworkPolicy 控制）。**不加密、不鉴权**：监控系统按业界惯例直拉。

`path` label 用 route template 而非原始 URI，避免 cardinality 爆炸：
- ✅ `path="/api/agents/:name"` 
- ❌ `path="/api/agents/rewriter"`、`path="/api/agents/translator"`...

## Worker 端不引入 Gin

Worker 只需要暴露 `/health` `/ready` `/metrics` 三个静态端点，没有路由复杂度。用标准库 `http.NewServeMux` + `net/http` 起独立服务足够，减少依赖。

```go
mux := http.NewServeMux()
mux.HandleFunc("/health", liveness)
mux.HandleFunc("/ready", readiness)
mux.Handle("/metrics", promhttp.Handler())
```

## OpenAPI / Swagger 暂不引入

v0.1 通过 Markdown 文档维护 API。v0.2 接入 `huma` 或 `oapi-codegen` 自动生成。本 proposal 不引入避免 framework 锁死。

## 暂不引入的库

| 库 | 暂不引入原因 |
|----|-------------|
| gin-contrib/sessions | 不需要服务端 session（JWT 无状态） |
| gin-contrib/gzip | 大部分流量是 SSE 不压缩，REST 压缩交给 Ingress |
| gorilla/websocket | v0.1 不用 WebSocket（SSE 已足够） |
| huma/oapi-codegen | 见上 |
