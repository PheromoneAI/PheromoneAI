# Change: HTTP 服务器骨架

## Why

pheromoneai 后端按职责拆为四个独立 binary（详见 `bootstrap-go-monorepo`）：

- **admin**：B 端后台 API（`/api/*` JWT 域）
- **gateway**：外部 API（`/api/v1/*` Bearer/HMAC 域）+ A2A（`/a2a/*`）+ 公开分享（`/share/*`）
- **worker**：eino 执行引擎（无业务 HTTP）
- **cronjobs**：定时任务（无业务 HTTP）

admin 与 gateway 都需要 HTTP server，且**装配模板高度一致**（中间件 / 错误处理 / 健康检查 / Graceful Shutdown）；worker 仅需轻量 probe + metrics。本 proposal 提供一份可复用的 `internal/httpserver` 包，admin / gateway 各自 main 通过传入路由组装器构造独立 server。

在加业务路由前确立 HTTP 框架、错误处理、中间件链、CORS、超时、Graceful Shutdown 等基础，避免每个 cmd 重复造轮子。

## What Changes

- 新增能力 `http-server`：可复用的 HTTP 服务器装配模板 + 基础中间件链
- 选用 **`gin-gonic/gin v1.10+`** 作为 HTTP 框架（社区主流、路由分组清晰、context API 丰富）
- 新建 `internal/httpserver` 公共包（admin / gateway 共用）：
  - `Server` 结构 + `New(cfg, deps, mount) *Server`
  - 内置中间件链（按顺序）：
    1. RequestID 注入（uuid v4 / W3C traceparent 解析）
    2. slog 请求日志（结构化）
    3. Prometheus metrics 中间件（请求数 / 延迟 P50/P95/P99）
    4. CORS（按 env 区分 allowed origins）
    5. Panic 恢复（统一 5xx 响应 + 上报）
    6. 请求体大小限制（默认 10MB）
  - 通用 handler：`/health`、`/ready`、`/metrics`（pprof 可选）
- admin / gateway 各自 main 调 `httpserver.New(cfg, deps, mountFunc)` 注入业务路由组装器
- 端口分配（默认）：
  - admin `:8080`（B 端后台 + Web 调用）
  - gateway `:8081`（外部 API + A2A + 分享）
  - worker `:8090`（仅 /health + /metrics + /ready）
- 统一错误响应 schema：`{"error": "code", "message": "...", "details": {...}, "trace_id": "..."}`
- HTTP server 配置：`ReadTimeout / WriteTimeout / IdleTimeout / MaxHeaderBytes` 显式设置
- Graceful Shutdown：SIGTERM 后停止接收新请求 + 等待现有请求完成（最长 30s）
- Worker 端：`internal/worker/probe.go` 独立轻量 mux 在 `:8090`，不引入 Gin

## Impact

- 影响 spec：新增 `http-server`
- 影响代码：
  - 新建 `internal/httpserver/server.go`：Server 结构、`New(cfg, deps, mount) *Server`、`Run(ctx) error`、`Shutdown(ctx) error`
  - 新建 `internal/httpserver/middleware/`：requestid.go、logging.go、metrics.go、cors.go、recover.go、bodylimit.go
  - 新建 `internal/httpserver/handler/health.go`：通用 `/health` 和 `/ready` handler
  - 新建 `internal/httpserver/router.go`：通用挂载点 + business route 接入接口
  - 修改 `cmd/admin/main.go`：组合 server（端口 8080）+ 启动 + 信号处理（业务 mount 函数留空，后续 proposal 添加）
  - 修改 `cmd/gateway/main.go`：组合 server（端口 8081）+ 同上
  - 修改 `internal/config/config.go`：扩展 `HTTPConfig`，含独立的 `Admin` 和 `Gateway` 子段
  - 新建 `pkg/httperr/`：统一错误响应类型（业务模块共享）
  - Worker 端：`internal/worker/probe.go` 独立轻量 mux 提供 `/health` `/metrics` `/ready`（端口 8090）

## Dependencies

- `bootstrap-go-monorepo`（提供 4 个 cmd 入口）
- `bootstrap-config-and-logging`
- `bootstrap-postgres-and-redis`（`/ready` 探针需要 ping DB 和 Redis）

## Non-goals

- 不写业务路由（由各业务 proposal 增量添加，按路由归属表挂在 admin 或 gateway 上，见 `openspec/ARCHITECTURE.md`）
- 不引入 gRPC（v0.1 全部 HTTP/JSON）
- 不引入 fiber / chi / echo（Gin 已确定）
- 不实现 OpenAPI/Swagger 自动生成（v0.2 接入 huma 或 oapi-codegen，本 proposal 仅手写注解占位）
- 不实现 OTel HTTP middleware（运维 proposal 接入）
- 不实现 admin / gateway 之间的服务发现（同一 K8s 集群，通过 Service DNS 直连）
