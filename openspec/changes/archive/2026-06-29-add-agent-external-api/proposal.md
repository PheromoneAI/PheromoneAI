# Change: Agent 外部 API 端点

## Why

`agent-platform` spec 已定义三个外部端点：

- `POST /api/v1/agents/{id}/runs/stream`（SSE 流式）
- `POST /api/v1/agents/{id}/runs/wait`（同步等待）
- `GET /api/v1/agents/{id}/runs/{rid}`（查询状态）

`add-agent-credentials` 已实现 Bearer / HMAC 双模认证中间件。本 proposal 把它们组装成完整的外部 API 端点：

1. 路由组挂载 + 认证中间件
2. `wait` / `stream` 入口写 `runs` 表（status=pending）的逻辑
3. **暂不接 Worker 执行**——`stream` 端点先返回"等待 Worker 完成"占位（订阅 Redis 但 Worker 还没实现），由 Phase 6 `add-gateway-sse-and-sandbox` 替换为完整 SSE 实现
4. **暂不接 SSE 转发**——`runs` 表写入与状态查询接口完整，转发逻辑由 Phase 6 接管

本 proposal **只**实现：
- 路由 + 认证中间件接入
- runs 表 INSERT + status 查询 (GET /runs/{rid})
- wait 端点的"轮询 runs.status" 实现（占位，Phase 6 升级为 Redis 订阅）

## What Changes

- 新增外部 API 路由组 `/api/v1`：
  - 中间件链：限流（占位）→ Authenticator → handler
- 新增 handler：
  - `POST /api/v1/agents/{id}/runs/stream` — 占位实现：写 runs 表，但响应仍为 SSE 头 + 单一 `{type:"pending", run_id}` 事件后关闭（Phase 6 升级）
  - `POST /api/v1/agents/{id}/runs/wait` — 写 runs 表 + 轮询 `runs.status` 5 分钟（无 Worker 时永远 timeout，但接口稳定）
  - `GET /api/v1/agents/{id}/runs/{rid}` — 查询 runs 表返回完整状态
- 新增 sqlc 查询：
  - `CreateRun(...)` — INSERT runs status=pending
  - `GetRunByID(run_id) → row`
  - `WaitRunCompletion(run_id, deadline)` — 轮询 helper
- 新增 thread_id 生成规则：用户未传则 `external-{agent_id}-{nanoid(12)}`
- 新增 metadata_json 字段填充：`{"source": "external_api", "client_ip": ..., "client_ua": ..., "auth_method": "bearer|hmac"}`
- 错误码：`agent_disabled`（status≠published）/ `run_timeout` (504) / `run_not_found` (404)

## Impact

- 影响 spec：`agent-platform` ADDED Requirements（外部端点路由组、认证装配、runs 表写入流程、wait 占位实现）
- 影响代码：
  - 新建 `internal/gateway/handler/external_api_handler.go`
  - 新建 `internal/store/pg/queries/runs.sql`
  - 修改 `internal/gateway/server.go` 注册 `/api/v1` 路由组
  - 修改 main：初始化 Authenticator 注入 handler

## Dependencies

- `add-schema-runs-and-runtime`（runs 表）
- `add-agent-credentials`（Authenticator 中间件）
- `add-agent-crud-lifecycle`（Agent CRUD + status 校验）
- `bootstrap-postgres-and-redis`（PG / Redis）
- `bootstrap-http-server`（Gin 路由 / SSE 基础）

## Non-goals

- 不实现 SSE 真实事件转发（`add-gateway-sse-and-sandbox` 接管）
- 不实现 Worker 执行 Agent（`add-worker-with-eino` 接管）
- 不实现 Redis Stream 订阅（`add-streambridge-redis` 接管）
- 不实现 cancel 端点（`add-run-cancel-mechanism`）
- 不实现外部回调 / 异步 MCP（`add-async-mcp-callback`）
- 不实现配额校验（`add-rate-limit-quota`，本 proposal 仅占位中间件）
- 不实现 IM 渠道入口（v0.2）
- 不实现 wait 端点的实时唤醒（占位用 1s 轮询 + 总超时 5 分钟，Phase 6 用 Redis Sub 替换）
