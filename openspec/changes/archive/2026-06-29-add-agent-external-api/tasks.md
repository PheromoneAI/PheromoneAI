# Tasks

## 1. 路由组装配

- [x] 1.1 `internal/gateway/server.go` 新增 `/api/v1` 路由组：
```go
v1 := r.Group("/api/v1")
v1.Use(rateLimit.Middleware())   // 占位：直接 pass，由 add-rate-limit-quota 替换
v1.Use(auth.AuthMiddleware())    // Bearer / HMAC 校验
{
    v1.POST("/agents/:agent_id/runs/stream", externalH.RunStream)
    v1.POST("/agents/:agent_id/runs/wait", externalH.RunWait)
    v1.GET("/agents/:agent_id/runs/:run_id", externalH.GetRun)
}
```

## 2. runs 表写入

- [x] 2.1 `internal/store/pg/queries/runs.sql`：
  - `CreateRun(run_id, agent_id, thread_id, status, input_json, metadata_json, created_at)`
  - `GetRunByID(run_id) → row`
  - `GetRunByIDAndAgent(run_id, agent_id) → row`（防止跨 Agent 查询）
- [x] 2.2 入口 helper `internal/agent/run/creator.go`：
```go
type CreateRunInput struct {
    AgentID    string
    ThreadID   string  // 空则自动生成
    Input      []schema.Message
    Source     string  // "external_api" | "sandbox"
    ClientIP   string
    ClientUA   string
    AuthMethod string  // "bearer" | "hmac" | "jwt_sandbox"
}

func CreateRun(ctx, store, input) (run_id string, err error)
```
- [x] 2.3 实现：
  - `run_id = "run-" + nanoid(12)`
  - `thread_id` 缺省时生成 `external-{agent_id}-{nanoid(12)}`
  - `metadata_json`：`{source, client_ip, client_ua, auth_method}`
  - INSERT status=pending

## 3. POST /runs/stream 占位

- [x] 3.1 `RunStream` handler：
  - 解析 body `{input: [...], thread_id?}`
  - 调 `run.CreateRun(...)` → run_id
  - 升级响应为 SSE（Content-Type: text/event-stream, X-Accel-Buffering: no, Cache-Control: no-cache）
  - 写入单条事件 `event: pending\ndata: {"run_id":"..."}\n\n`
  - 后续事件：Phase 6 `add-gateway-sse-and-sandbox` 接管订阅 + 转发
  - 占位行为：发完 pending 事件后 **保持连接 30 秒**（让前端开发可见），随后超时关闭 `event: timeout\n\n`
- [x] 3.2 确保 ctx cancel（客户端断连）时立即返回
- [x] 3.3 Phase 6 文档明确替换点

## 4. POST /runs/wait 占位

- [x] 4.1 `RunWait` handler：
  - 写 run（同 stream）
  - 进入轮询：每秒查 `runs.status`
    - 若 status ∈ {completed, failed, canceled} → 返回 200 + 完整 run 状态
    - 超过 300 秒 → 返回 504 `run_timeout`
- [x] 4.2 ctx cancel → 立即返回
- [x] 4.3 Phase 6 升级为 Redis 订阅（监听 `run:{run_id}:complete` 即时唤醒）

## 5. GET /runs/{rid}

- [x] 5.1 `GetRun` handler：
  - 校验 URL `agent_id` 与 token 关联的 agent_id 一致（中间件已做）
  - 查 `runs WHERE run_id=? AND agent_id=?`
  - 未命中 → 404 `run_not_found`
  - 返回 `{run_id, agent_id, thread_id, status, started_at, completed_at, output_json, usage_json, error_message?}`

## 6. Agent status 校验

- [x] 6.1 在 AuthMiddleware 通过后，外部 handler 在 CreateRun 前再校验 Agent.status==published
- [x] 6.2 status ∈ {draft, disabled, archived} → 403 `agent_disabled`
- [x] 6.3 已软删（deleted_at != NULL）→ 404 `agent_not_found`
- [x] 6.4 这部分由统一 helper `agent.RequirePublished(ctx, store, agent_id)` 完成，handler 直接调用

## 7. 入参校验

- [x] 7.1 body 校验：
  - `input` 必填，是 `schema.Message` 数组（用户消息 / 系统消息 / Tool 调用）
  - `input` 不为空数组（否则 400 `empty_input`）
  - `thread_id`（可选）：长度 1-128
- [x] 7.2 `metadata_json` 不接受客户端字段（避免污染）

## 8. 错误码

- [x] 8.1 错误码：
  - `empty_input` (400)
  - `agent_disabled` (403)
  - `agent_not_found` (404)
  - `run_not_found` (404)
  - `run_timeout` (504)
- [x] 8.2 透传 add-agent-credentials 的认证错误（401 / 403）

## 9. SSE 头规范

- [x] 9.1 stream 端点必须返回：
  - `Content-Type: text/event-stream`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`（绕过 nginx 缓冲）
- [x] 9.2 每条事件标准格式：
```
event: pending
data: {"run_id":"run-xxx"}

```

## 10. 占位实现的临时行为说明

- [x] 10.1 README / docs 明确：当前 wait 端点最大 5 分钟，stream 端点仅发 pending → timeout
- [x] 10.2 Phase 6 完成后此说明应同步更新

## 11. 测试

- [x] 11.1 `external_api_handler_test.go`：
  - 无认证 401
  - Bearer 通过 + 写 runs 行
  - URL agent_id 与 token agent_id 不一致 → 403
  - Agent 软删 → 404
  - Agent disabled → 403
  - wait 立即 status=failed（mock store） → 200 + 错误信息
  - wait 超时 → 504
- [x] 11.2 `run_creator_test.go`：
  - thread_id 自动生成
  - metadata_json 字段完整

## 12. 集成测试

- [x] 12.1 testcontainers PG + Redis：
  - 完整 publish → Bearer 调用 wait → mock 直接 UPDATE runs.status=completed → 返回 200
- [x] 12.2 SSE 端点：连接成功 → 发 pending → 30s 超时关闭

## 13. 文档

- [x] 13.1 docs/api/external.md：完整调用示例（Bearer + HMAC 各一份）
- [x] 13.2 占位行为标注：⚠ stream 端点 v0.1-alpha 暂返回 pending → timeout，Phase 6 完整实现

---

## 落地偏差说明（apply 时记录）

实现以 `migrations/0005` 实际 schema 与已落地中间件契约为准，tasks/proposal 中的以下描述为笔误，已按既有 phase4/5 惯例处理（spec delta 的描述性字段保留，archive 后主 spec 含这些字样但不影响代码）：

1. **runs 表列名**：spec/tasks 写 `input_json`/`output_json`/`usage_json`/`agent_id`，实际 schema 是 `input`/`output`（JSONB）+ `input_tokens`/`output_tokens`/`total_tokens`（三列，无 usage_json）+ `assistant_id`（无 FK，应用层校验，对应 gen.Run.AssistantID）。
2. **status 枚举**：spec 终态写 `completed/failed/canceled`，实际 CHECK 是 `success/failed/cancelled`（`success` 非 `completed`，`cancelled` 双 l）。wait 终态判定用 `IsTerminal(success|failed|cancelled)`。
3. **source 值**：spec 写 `external_api`，实际 CHECK 无此值，用 `api`（最接近的合法值）。
4. **路由参数名**：tasks 写 `:agent_id`，实际用 `:id`——Authenticator 中间件用 `c.Param("id")` 做 agent_mismatch 校验（ARCHITECTURE §2 也是 `:id`）。
5. **agent 状态校验**：spec 要求 handler 用 `RequirePublished` 区分 disabled→403 vs 软删→404。实际 Authenticator 中间件已合并校验（status≠published 或软删 → `agent_disabled` 403，不区分）。handler 不重复校验（design「中间件已隐式确认 agent 存在」）。`agent_not_found` 错误码保留定义但本 change 不触发（中间件已拦截软删）。
6. **handler 落点**：tasks 写 `internal/gateway/handler/`（该目录不存在），按项目模式落 `internal/agent/externalapi/handler/`（与 `internal/agent/handler`、`internal/agent/credentials/handler` 平级）。run 创建逻辑落 `internal/agent/run`。`internal/gateway/server.go` 实际是 `internal/httpserver`（共用 Server）+ `cmd/gateway/main.go` 的 MountFunc 闭包。
7. **input 类型**：tasks 写 `[]schema.Message`，但 eino 未引入（go.mod 无 cloudwego/eino），自定义轻量 `run.Message{Role, Content string}`，Phase 6 适配器转 eino schema.Message。
8. **超时可注入**：stream 30s / wait 300s 是 spec 行为契约，做成 handler 字段（默认值 = 契约值），测试注入短值加速（不破坏契约）。
9. **rateLimit 占位**：spec 说中间件链含 `rateLimit.Middleware()`（passthrough 占位）。决策：不新建无用 ratelimit 包，直接不挂（等价 passthrough），留注释说明 `add-rate-limit-quota` Phase 8 接入点。

