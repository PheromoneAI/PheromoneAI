# http-server Specification

## Purpose
TBD - created by archiving change bootstrap-http-server. Update Purpose after archive.
## Requirements
### Requirement: HTTP 框架与多实例装配

系统 SHALL 使用 `gin-gonic/gin v1.10+` 作为 HTTP 框架，提供可复用的 `internal/httpserver` 公共包，admin（端口 8080）和 gateway（端口 8081）两个 binary 复用同一份装配代码。Worker 不使用 Gin，仅用 `net/http.ServeMux` 提供轻量 probe。

#### Scenario: 共用 Server 类型

- **WHEN** admin 或 gateway main 调用 `httpserver.New(instance, cfg, deps, mountFn)`
- **THEN** 返回的 `*Server` 持有 `*gin.Engine`
- **AND** instance label 用于 metrics / logging 分桶（admin / gateway）
- **AND** Engine 处于 `cfg.App.Env=="production"` 时为 ReleaseMode，否则 DebugMode

#### Scenario: 端口分配

- **GIVEN** 默认配置
- **THEN** admin 监听 `:8080`、gateway 监听 `:8081`、worker probe 监听 `:8090`
- **AND** 三者通过 K8s Service 各自独立暴露
- **AND** SHALL NOT 共享端口

#### Scenario: HTTP server 超时设置

- **GIVEN** `http.Server` 实例
- **THEN** SHALL 显式配置：
  - `ReadTimeout` = cfg.ReadTimeout
  - `WriteTimeout` = cfg.WriteTimeout
  - `IdleTimeout` = cfg.IdleTimeout
  - `MaxHeaderBytes` = cfg.MaxHeaderBytes
- **AND** 不使用 Go `http.Server` 的零值默认值（零值无超时，会被慢客户端打满）

#### Scenario: 生产 CORS 不允许 *

- **WHEN** cfg.App.Env=="production" AND admin 或 gateway 任一实例的 `CORS.AllowedOrigins` 包含 `*`
- **THEN** `config.Validate` 返回 error，错误码 `cors_wildcard_in_production`
- **AND** 启动失败

#### Scenario: 业务路由通过 MountFunc 注入

- **GIVEN** admin / gateway 各自的业务路由由后续 proposal 通过 `mount MountFunc` 注入
- **WHEN** `httpserver.New(instance, cfg, deps, mount)`
- **THEN** Server 内部先挂载通用路由（/health /ready /metrics）
- **AND** 再调用 mount 函数挂载业务路由
- **AND** mount 函数为 nil 时仅有通用路由可用（启动期占位场景）

### Requirement: RequestID 与 TraceContext 中间件

系统 SHALL 在所有请求最早阶段注入 RequestID，并尝试解析 W3C `traceparent` 头提取 trace_id 注入 logging context。

#### Scenario: 入站含 X-Request-Id

- **WHEN** 请求头含 `X-Request-Id: abc-123`
- **THEN** 中间件复用该值
- **AND** 写入 `gin.Context` 中 key=`request_id`
- **AND** 响应头 `X-Request-Id: abc-123` 回显

#### Scenario: 入站不含 X-Request-Id

- **WHEN** 请求头未携带
- **THEN** 中间件生成 UUID v4
- **AND** 写入 context 和响应头

#### Scenario: 解析 traceparent

- **WHEN** 请求头 `traceparent: 00-{32hex}-{16hex}-01`
- **THEN** 中间件解析出 trace_id 和 span_id
- **AND** 通过 `logging.InjectTraceContext` 注入下游 logger
- **AND** 后续日志自动含 trace_id

### Requirement: 请求日志中间件

系统 SHALL 用 slog 记录每个 HTTP 请求的入站、出站日志，含 method、path、status、latency_ms、request_id、trace_id、instance（admin / gateway）。

#### Scenario: 正常请求

- **WHEN** 客户端发起请求至完成响应
- **THEN** 至少输出两条结构化 JSON 日志：
  - `event="http_request_started"`，含 method / path / remote_addr / user_agent / instance
  - `event="http_request_completed"`，含 status / latency_ms / bytes_in / bytes_out / instance
- **AND** 两条日志带相同 request_id

#### Scenario: 日志不含敏感请求体

- **GIVEN** 请求 body 含密码 / token
- **WHEN** 日志中间件记录请求
- **THEN** SHALL NOT 输出 body 内容
- **AND** 仅记录 content-length 和 content-type

### Requirement: Prometheus metrics 中间件

系统 SHALL 在 HTTP 中间件中暴露至少两个 Prometheus 指标：`http_requests_total` Counter 和 `http_request_duration_seconds` Histogram，含 instance 标签区分 admin / gateway。

#### Scenario: 指标 label

- **GIVEN** 一次请求
- **THEN** Counter 自增 `http_requests_total{instance=,method=,path=,status=}`
- **AND** instance ∈ {admin, gateway}
- **AND** path 使用 route template（如 `/api/agents/:name`），不是实际 URI
- **AND** Histogram 观测延迟，bucket 默认 `[5ms, 10ms, 25ms, 50ms, 100ms, 250ms, 500ms, 1s, 2.5s, 5s, 10s]`

#### Scenario: 高基数防护

- **WHEN** 不存在的路由被请求
- **THEN** path label 标记为 `not_found`，避免任意 URL 路径暴露成 label

### Requirement: CORS 中间件

系统 SHALL 实现标准 CORS 处理：preflight OPTIONS 直接响应、按配置返回允许的 Origin / Methods / Headers。admin 与 gateway 实例各自配置独立 AllowedOrigins。

#### Scenario: preflight 请求

- **WHEN** 浏览器发起 OPTIONS 预检请求，Origin 在 AllowedOrigins 中
- **THEN** 返回 204，附响应头：
  - `Access-Control-Allow-Origin`: 该 Origin
  - `Access-Control-Allow-Methods`: 配置允许的方法
  - `Access-Control-Allow-Headers`: 配置允许的头
  - `Access-Control-Max-Age`: 配置值

#### Scenario: 跨 Origin 实际请求

- **WHEN** 实际请求，Origin 在 AllowedOrigins 中
- **THEN** 响应附 `Access-Control-Allow-Origin` 和 `Access-Control-Allow-Credentials: true`
- **AND** 同时通过后续业务中间件

#### Scenario: Origin 不在白名单

- **WHEN** Origin 不在白名单
- **THEN** 响应头不附 CORS 字段，浏览器侧自然拦截
- **AND** 不返回 4xx（保持隐蔽性）

#### Scenario: admin 与 gateway 独立 CORS

- **GIVEN** admin 实例可能仅允许 Web 域，gateway 可能允许更广泛的外部域
- **WHEN** 配置生效
- **THEN** 两实例各自加载自己的 AllowedOrigins
- **AND** 跨实例不互相污染

### Requirement: Panic 恢复中间件

系统 SHALL 兜底所有未处理 panic，写 ERROR 日志含 stack，对客户端返回标准 500 错误体（不暴露 panic 详情）。

#### Scenario: 业务 panic

- **WHEN** handler 内发生 panic
- **THEN** Recover 中间件捕获
- **AND** 写 ERROR 日志含 `panic`、`stack`、`request_id`、`trace_id`、`instance`
- **AND** 响应 500，body 形如 `{"error":"internal_error","message":"internal server error","trace_id":"..."}`
- **AND** 响应头含 `X-Request-Id`

### Requirement: 请求体大小限制

系统 SHALL 限制 HTTP 请求体最大为 `cfg.MaxBodyBytes`（默认 10MB），超出时返回 413。admin 与 gateway 各自配置独立上限。

#### Scenario: 超大请求体

- **WHEN** 客户端发送 > 10MB 的请求体
- **THEN** Gateway 返回 413 Request Entity Too Large
- **AND** 响应 body 形如 `{"error":"body_too_large","message":"request body exceeds 10MB"}`

### Requirement: 统一错误响应

系统 SHALL 提供 `pkg/httperr.Error` 类型和 `Respond(c, err)` helper，所有业务 handler 通过返回 `*httperr.Error` 触发统一响应格式。

#### Scenario: 错误响应结构

- **WHEN** handler 返回 `httperr.New(404, "agent_not_found", "Agent 'rewriter' not found")`
- **THEN** Respond 写入 HTTP 404
- **AND** 响应 body：
```json
{
  "error": "agent_not_found",
  "message": "Agent 'rewriter' not found",
  "trace_id": "abc-123"
}
```

#### Scenario: 非 Error 类型 fallback

- **WHEN** handler 返回任意 `error` 但不是 `*httperr.Error`
- **THEN** Respond 视为 500 internal_error
- **AND** 写 ERROR 日志记录原始 error
- **AND** 响应 body 不暴露原始 error 内容

### Requirement: 健康检查双探针

系统 SHALL 在 admin、gateway、worker 三个进程提供相同语义的 `/health`（liveness，仅返回 200）和 `/ready`（readiness，检查 PG/Redis 连通性）两个独立探针。

#### Scenario: liveness

- **WHEN** `GET /health`
- **THEN** 始终返回 200 `{"status":"ok"}`
- **AND** 不检查任何依赖

#### Scenario: readiness ok

- **WHEN** `GET /ready` 且 PG + Redis 均可达
- **THEN** 返回 200 `{"status":"ready","postgres":"ok","redis":"ok"}`

#### Scenario: readiness 依赖故障

- **WHEN** PG ping 失败
- **THEN** 返回 503 Service Unavailable
- **AND** body `{"status":"not_ready","postgres":"error: <reason>","redis":"ok"}`
- **AND** 3 秒内必须返回（用 ctx timeout 控制）

### Requirement: Graceful Shutdown

系统 SHALL 在收到 SIGTERM 或 SIGINT 时停止接收新请求，等待现有请求完成（最长 cfg.ShutdownTimeout），超时后强制关闭。

#### Scenario: 信号触发

- **WHEN** 进程收到 SIGTERM
- **THEN** 主 ctx 被取消
- **AND** 调用 `http.Server.Shutdown(timeoutCtx)`
- **AND** 现有请求继续处理直到完成或超时

#### Scenario: 超时强制关闭

- **WHEN** Shutdown 超过 cfg.ShutdownTimeout
- **THEN** 调用 `http.Server.Close()` 强制断开所有连接
- **AND** 写 WARN 日志记录被强制断开的连接数

### Requirement: TrustedProxies 限定

系统 SHALL 仅信任配置中列出的代理 IP / CIDR 解析 `X-Forwarded-For`，避免客户端 IP 伪造。

#### Scenario: 配置生效

- **WHEN** `cfg.TrustedProxies = ["10.0.0.0/8"]`
- **THEN** `gin.Engine.SetTrustedProxies(...)` 调用
- **AND** 来自 10.x.x.x 的请求 X-Forwarded-For 被解析为真实 client IP
- **AND** 其他来源忽略 X-Forwarded-For，用 RemoteAddr

#### Scenario: 默认安全

- **WHEN** 配置未指定 TrustedProxies
- **THEN** SHALL 默认值 `["127.0.0.1"]`（仅本地回环）
- **AND** 生产部署必须显式配置 K8s 节点 CIDR

### Requirement: Worker 探针端点

系统 SHALL 在 Worker 进程独立提供 `/health` `/ready` `/metrics` 三个端点，绑定到独立端口（默认 `:8090`），不引入 Gin。

#### Scenario: Worker probe server

- **WHEN** Worker 启动完成
- **THEN** 在 `:8090` 启动独立 `net/http.ServeMux`，注册 health / ready / metrics handler
- **AND** ready 探针检查 PG + Redis 连通性

#### Scenario: 端口冲突回退

- **WHEN** `:8090` 被占用
- **THEN** 返回 error，进程 exit(1)
- **AND** 不静默 fallback 到其他端口

### Requirement: 头像上传端点

系统 SHALL 提供 `POST /api/uploads`（JWT 保护）端点，接收 multipart `file` 字段，将图片写入对象存储独立 bucket，返回可直接访问的稳定相对路径 URL。

#### Scenario: 上传成功

- **WHEN** POST /api/uploads 带合法 JWT，multipart 含 `file` 字段为 image/* 且 ≤2MB
- **THEN** 系统 SHALL 将文件写入 `pheromoneai-uploads` bucket，key 为 `RandomBase62 + 原扩展名`
- **AND** 返回 200，body 形如 `{ "url": "/api/uploads/{key}" }`

#### Scenario: 非图片类型

- **WHEN** 上传文件 Content-Type 非 image/*
- **THEN** 返回 415，错误码 `unsupported_media_type`

#### Scenario: 超过大小限制

- **WHEN** 上传文件超过 2MB
- **THEN** 返回 413，错误码 `file_too_large`

#### Scenario: 缺少 file 字段

- **WHEN** multipart 无 `file` 字段
- **THEN** 返回 400，错误码 `invalid_request`

#### Scenario: 未认证

- **WHEN** POST /api/uploads 不带 JWT 或 JWT 无效
- **THEN** 返回 401

### Requirement: 头像读取端点

系统 SHALL 提供 `GET /api/uploads/{key}`（**公开，不挂 JWT**）端点，从对象存储读取图片 bytes 返回，URL 永不过期，可安全存入 DB avatar 字段。安全靠 key 不可猜测（RandomBase62 充分长度）+ 仅存头像非敏感数据。

#### Scenario: 读取成功

- **WHEN** GET /api/uploads/{key} 且 key 存在
- **THEN** 返回 200，body 为图片 bytes
- **AND** 响应头设 `Content-Type` 为图片类型
- **AND** 响应头设 `Cache-Control: immutable, max-age=31536000`

#### Scenario: key 不存在

- **WHEN** GET /api/uploads/{key} 且 key 不存在
- **THEN** 返回 404

#### Scenario: 公开访问无需 JWT

- **WHEN** GET /api/uploads/{key} 不带 JWT
- **AND** key 存在
- **THEN** 仍返回 200（登录页/分享页未登录态可展示头像）

### Requirement: 业务路由组装契约

系统 SHALL 在后续业务 proposal 中通过提供 `MountFunc` 函数把业务路由挂到 admin 或 gateway 实例上，admin / gateway 内部各 cmd main 引用对应 MountFunc。路由归属严格按 `openspec/ARCHITECTURE.md` 中的路由归属表执行。

#### Scenario: admin 业务路由组装

- **GIVEN** 后续 proposal（如 add-team-management、add-agent-crud-lifecycle）
- **WHEN** 提供 `admin.MountTeams(s, g)`、`admin.MountAgents(s, g)` 等函数
- **THEN** `cmd/admin/main.go` 调用这些函数把路由挂到 admin 实例的 RouterGroup 上
- **AND** SHALL NOT 把这些路由挂到 gateway

#### Scenario: gateway 业务路由组装

- **GIVEN** 后续 proposal（如 add-agent-external-api、add-a2a-protocol）
- **WHEN** 提供 `gateway.MountExternalAPI(s, g)`、`gateway.MountA2A(s, g)` 等函数
- **THEN** `cmd/gateway/main.go` 调用这些函数挂到 gateway 实例
- **AND** SHALL NOT 把这些路由挂到 admin

#### Scenario: 路由跨实例规则

- **WHEN** 任何业务路由满足"JWT + RBAC 鉴权"
- **THEN** 必须挂在 admin 实例（不在 gateway）

- **WHEN** 任何业务路由满足"Bearer/HMAC 或 Service Token 鉴权"或属于公开端点（如 `/share/*`、`/.well-known/*`）
- **THEN** 必须挂在 gateway 实例（不在 admin）

#### Scenario: 头像上传路由归属

- **WHEN** 提供 `admin.MountUploads(s, g)`
- **THEN** `POST /api/uploads` 挂 JWT 保护组，`GET /api/uploads/{key}` 挂公开组
- **AND** 两者均挂在 admin 实例

