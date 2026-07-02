# Tasks

## 1. HTTP 框架与依赖

- [x] 1.1 `go get github.com/gin-gonic/gin v1.10+`（实际 v1.12.0）
- [x] 1.2 `go get github.com/google/uuid`（RequestID 生成）
- [x] 1.3 `go get github.com/prometheus/client_golang`（metrics，v1.23.2）

## 2. 配置扩展

- [x] 2.1 `internal/config/config.go` 扩展，分 `Admin` / `Gateway` 子段：
```go
type HTTPConfig struct {
    Admin   HTTPInstanceConfig `mapstructure:"admin"`
    Gateway HTTPInstanceConfig `mapstructure:"gateway"`
}

type HTTPInstanceConfig struct {
    Addr            string        `mapstructure:"addr"`           // admin: ":8080" / gateway: ":8081"
    ReadTimeout     time.Duration `mapstructure:"read_timeout"`    // 30s
    WriteTimeout    time.Duration `mapstructure:"write_timeout"`   // 30s
    IdleTimeout     time.Duration `mapstructure:"idle_timeout"`    // 120s
    ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"` // 30s
    MaxHeaderBytes  int           `mapstructure:"max_header_bytes"` // 1MB
    MaxBodyBytes    int64         `mapstructure:"max_body_bytes"`  // 10MB
    CORS            CORSConfig    `mapstructure:"cors"`
    TrustedProxies  []string      `mapstructure:"trusted_proxies"` // 限定 X-Forwarded-For 解析来源
}

type CORSConfig struct {
    AllowedOrigins []string `mapstructure:"allowed_origins"`
    AllowedMethods []string `mapstructure:"allowed_methods"`
    AllowedHeaders []string `mapstructure:"allowed_headers"`
    ExposeHeaders  []string `mapstructure:"expose_headers"`
    MaxAge         int      `mapstructure:"max_age"`
}
```
- [x] 2.2 `Validate`：生产环境两个实例的 `CORS.AllowedOrigins` 均不允许含 `*`
- [x] 2.3 `default.yaml` 写入默认值，admin 与 gateway 各一份（含 development/production overlay + .env.example）

## 3. 统一错误响应类型

- [x] 3.1 创建 `pkg/httperr/error.go`：
```go
type Error struct {
    Status  int            `json:"-"`
    Code    string         `json:"error"`
    Message string         `json:"message"`
    Details map[string]any `json:"details,omitempty"`
}

func New(status int, code, message string) *Error
func (e *Error) WithDetail(key string, value any) *Error
func (e *Error) Error() string

// 常用工厂
var (
    ErrUnauthorized = New(401, "unauthorized", "...")
    ErrForbidden    = New(403, "forbidden", "...")
    ErrNotFound     = New(404, "not_found", "...")
    ErrConflict     = New(409, "conflict", "...")
    ErrValidation   = New(422, "validation_failed", "...")
    ErrInternal     = New(500, "internal_error", "...")
)
```
- [x] 3.2 `pkg/httperr/handler.go`：`func Respond(c *gin.Context, err error)` 中央错误响应
  - 是 `*Error` 类型 → 用其 Status/Code
  - 否则视为 500 internal_error
  - 自动附加 `trace_id`（从 ctx 取）

## 4. 中间件实现（共用包 internal/httpserver/middleware）

- [x] 4.1 `middleware/requestid.go`：
  - 检查请求头 `X-Request-Id`，存在则用；否则生成 UUID v4
  - 写入 `gin.Context` 和响应头 `X-Request-Id`
  - 同时解析 `traceparent`（W3C Trace Context），有则提取 trace_id 注入 logging context
- [x] 4.2 `middleware/logging.go`：
  - 请求开始记录：method / path / remote_addr / user_agent
  - 请求结束记录：status / latency_ms / bytes_in / bytes_out
  - 用 slog 输出，附 request_id 和 trace_id
  - 接受 `instance` label（admin / gateway）便于 Loki 分桶
- [x] 4.3 `middleware/metrics.go`：
  - Counter `http_requests_total{instance,method,path,status}`（instance ∈ {admin, gateway}）
  - Histogram `http_request_duration_seconds{instance,method,path}`
  - path 用 route template（如 `/api/agents/:name`）避免 cardinality 爆炸
- [x] 4.4 `middleware/cors.go`：实现标准 CORS preflight 处理（避免引入 gin-contrib/cors 简化依赖）
- [x] 4.5 `middleware/recover.go`：
  - panic → 写 ERROR 日志 + stack
  - 响应 500 internal_error
  - 不暴露 panic 详情给客户端
- [x] 4.6 `middleware/bodylimit.go`：包装 `c.Request.Body = http.MaxBytesReader(...)`

## 5. 健康检查（共用）

- [x] 5.1 `handler/health.go`：
  - `GET /health`（liveness）：返回 200 `{"status":"ok"}`，不检查依赖
  - `GET /ready`（readiness）：调 `pg.Ping(ctx)` + `redis.Ping(ctx)`，任一失败返回 503
- [x] 5.2 ready 探针并发检查，3 秒内必须返回（用 ctx 控制）
- [x] 5.3 admin / gateway / worker 三处都挂载（同一份代码，逻辑抽到 internal/health，gin handler 与 worker mux 共用）

## 6. Server 装配（公共包）

- [x] 6.1 `internal/httpserver/server.go`：
```go
type Instance string  // "admin" | "gateway"

type Deps struct {
    PG    *pg.Client
    Redis *redisstore.Client
}

type MountFunc func(s *Server, g *gin.RouterGroup)  // 业务路由组装器

type Server struct {
    instance Instance
    cfg      config.HTTPInstanceConfig
    engine   *gin.Engine
    http     *http.Server
    deps     Deps
}

func New(instance Instance, cfg config.HTTPInstanceConfig, deps Deps, mount MountFunc) *Server
func (s *Server) Run(ctx context.Context) error    // 阻塞直到 ctx 取消
func (s *Server) Shutdown(ctx context.Context) error
func (s *Server) Engine() *gin.Engine             // 让业务 proposal 挂路由（一般用 RouterGroup helper）
```
- [x] 6.2 `Run` 内部：
  - 启动 `http.Server`
  - 监听 ctx 取消
  - ctx 取消后调 `http.Server.Shutdown(timeoutCtx)`
- [x] 6.3 默认禁用 `gin.SetMode(gin.ReleaseMode)`（生产）/ DebugMode（dev），根据 `cfg.App.Env`
- [x] 6.4 设置 `TrustedProxies`，仅信任内网网段（避免 X-Forwarded-For 伪造）
- [x] 6.5 admin / gateway 共用此 Server，instance 仅作为指标 / 日志 label

## 7. Router 组装接口

- [x] 7.1 `internal/httpserver/router.go`：
```go
// 通用挂载：/health /ready /metrics
func mountCommon(s *Server) {
    e := s.Engine()
    e.GET("/health", health.Liveness)
    e.GET("/ready", health.Readiness(s.Deps()))
    e.GET("/metrics", gin.WrapH(promhttp.Handler()))
}

// 业务路由通过 MountFunc 注入
func (s *Server) mount(fn MountFunc) {
    mountCommon(s)
    if fn != nil {
        fn(s, s.engine.Group(""))
    }
}
```
- [x] 7.2 后续业务 proposal 中的 mount 函数：
  - admin 端：`admin.MountRoutes(s, g)` 挂载 `/api/auth/*`、`/api/teams/*`、`/api/agents/*`、`/api/admin/*` 等
  - gateway 端：`gateway.MountRoutes(s, g)` 挂载 `/api/v1/*`、`/a2a/*`、`/share/*`、`/agents/*/.well-known/*`
  - （本 change 仅确立 MountFunc 契约 + router.go 文档，业务路由由后续 proposal 注入）

## 8. cmd/admin/main.go 集成

- [x] 8.1 改造：
  - 加载 config + slog
  - 连 PG + Redis（构造 Deps）
  - `server := httpserver.New(httpserver.Admin, cfg.HTTP.Admin, deps, nil /* admin mount fn 由 add-team-management 等后续 proposal 注入 */)`
  - 用 `errgroup` 同时跑：HTTP server / 信号监听
  - 收到 SIGTERM → cancel 主 ctx → server.Shutdown
- [x] 8.2 启动后输出 INFO 日志 `pheromoneai-admin listening on :8080`（实际由 httpserver.Run 输出 `http server listening` 含 instance=admin + addr）

## 9. cmd/gateway/main.go 集成

- [x] 9.1 改造：
  - 同上，但 instance = httpserver.Gateway，端口 8081
  - mount 函数留空（后续 add-agent-external-api / add-a2a-protocol 等注入）
- [x] 9.2 启动后输出 `pheromoneai-gateway listening on :8081`（同上，instance=gateway + addr=:8081）

## 10. Worker 端轻量探针

- [x] 10.1 `internal/worker/probe.go`：用 `net/http` 标准库起独立 mux 在 `:8090`
- [x] 10.2 提供 `/health`、`/ready`（同样检查 PG/Redis）、`/metrics`
- [x] 10.3 不引入 gin（worker 不需要路由灵活性）

## 11. 测试

- [x] 11.1 `middleware/*_test.go`：每个中间件单测（用 `httptest.NewRecorder`）
- [x] 11.2 `handler/health_test.go`：mock PG/Redis ping，验证 ready 200 / 503 分支
- [x] 11.3 `server_test.go`：测启动 + Shutdown 完整生命周期
- [x] 11.4 admin / gateway 各起一个测试 server，验证端口隔离 + 业务路由可挂（+ cmd/gateway E2E 集成测试连真实 PG/Redis）

## 12. 文档

- [x] 12.1 `docs/operations.md` 增加 HTTP 配置段、CORS 注意事项、CORS 与 SSE 联动
- [x] 12.2 列出 admin / gateway / worker 三个进程的端口分配 + 公开/内网定位
- [x] 12.3 列出所有内置中间件及其放置顺序
