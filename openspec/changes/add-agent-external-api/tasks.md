# Tasks

## 1. 路由组装配

- [ ] 1.1 `internal/gateway/server.go` 新增 `/api/v1` 路由组：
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

- [ ] 2.1 `internal/store/pg/queries/runs.sql`：
  - `CreateRun(run_id, agent_id, thread_id, status, input_json, metadata_json, created_at)`
  - `GetRunByID(run_id) → row`
  - `GetRunByIDAndAgent(run_id, agent_id) → row`（防止跨 Agent 查询）
- [ ] 2.2 入口 helper `internal/agent/run/creator.go`：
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
- [ ] 2.3 实现：
  - `run_id = "run-" + nanoid(12)`
  - `thread_id` 缺省时生成 `external-{agent_id}-{nanoid(12)}`
  - `metadata_json`：`{source, client_ip, client_ua, auth_method}`
  - INSERT status=pending

## 3. POST /runs/stream 占位

- [ ] 3.1 `RunStream` handler：
  - 解析 body `{input: [...], thread_id?}`
  - 调 `run.CreateRun(...)` → run_id
  - 升级响应为 SSE（Content-Type: text/event-stream, X-Accel-Buffering: no, Cache-Control: no-cache）
  - 写入单条事件 `event: pending\ndata: {"run_id":"..."}\n\n`
  - 后续事件：Phase 6 `add-gateway-sse-and-sandbox` 接管订阅 + 转发
  - 占位行为：发完 pending 事件后 **保持连接 30 秒**（让前端开发可见），随后超时关闭 `event: timeout\n\n`
- [ ] 3.2 确保 ctx cancel（客户端断连）时立即返回
- [ ] 3.3 Phase 6 文档明确替换点

## 4. POST /runs/wait 占位

- [ ] 4.1 `RunWait` handler：
  - 写 run（同 stream）
  - 进入轮询：每秒查 `runs.status`
    - 若 status ∈ {completed, failed, canceled} → 返回 200 + 完整 run 状态
    - 超过 300 秒 → 返回 504 `run_timeout`
- [ ] 4.2 ctx cancel → 立即返回
- [ ] 4.3 Phase 6 升级为 Redis 订阅（监听 `run:{run_id}:complete` 即时唤醒）

## 5. GET /runs/{rid}

- [ ] 5.1 `GetRun` handler：
  - 校验 URL `agent_id` 与 token 关联的 agent_id 一致（中间件已做）
  - 查 `runs WHERE run_id=? AND agent_id=?`
  - 未命中 → 404 `run_not_found`
  - 返回 `{run_id, agent_id, thread_id, status, started_at, completed_at, output_json, usage_json, error_message?}`

## 6. Agent status 校验

- [ ] 6.1 在 AuthMiddleware 通过后，外部 handler 在 CreateRun 前再校验 Agent.status==published
- [ ] 6.2 status ∈ {draft, disabled, archived} → 403 `agent_disabled`
- [ ] 6.3 已软删（deleted_at != NULL）→ 404 `agent_not_found`
- [ ] 6.4 这部分由统一 helper `agent.RequirePublished(ctx, store, agent_id)` 完成，handler 直接调用

## 7. 入参校验

- [ ] 7.1 body 校验：
  - `input` 必填，是 `schema.Message` 数组（用户消息 / 系统消息 / Tool 调用）
  - `input` 不为空数组（否则 400 `empty_input`）
  - `thread_id`（可选）：长度 1-128
- [ ] 7.2 `metadata_json` 不接受客户端字段（避免污染）

## 8. 错误码

- [ ] 8.1 错误码：
  - `empty_input` (400)
  - `agent_disabled` (403)
  - `agent_not_found` (404)
  - `run_not_found` (404)
  - `run_timeout` (504)
- [ ] 8.2 透传 add-agent-credentials 的认证错误（401 / 403）

## 9. SSE 头规范

- [ ] 9.1 stream 端点必须返回：
  - `Content-Type: text/event-stream`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`（绕过 nginx 缓冲）
- [ ] 9.2 每条事件标准格式：
```
event: pending
data: {"run_id":"run-xxx"}

```

## 10. 占位实现的临时行为说明

- [ ] 10.1 README / docs 明确：当前 wait 端点最大 5 分钟，stream 端点仅发 pending → timeout
- [ ] 10.2 Phase 6 完成后此说明应同步更新

## 11. 测试

- [ ] 11.1 `external_api_handler_test.go`：
  - 无认证 401
  - Bearer 通过 + 写 runs 行
  - URL agent_id 与 token agent_id 不一致 → 403
  - Agent 软删 → 404
  - Agent disabled → 403
  - wait 立即 status=failed（mock store） → 200 + 错误信息
  - wait 超时 → 504
- [ ] 11.2 `run_creator_test.go`：
  - thread_id 自动生成
  - metadata_json 字段完整

## 12. 集成测试

- [ ] 12.1 testcontainers PG + Redis：
  - 完整 publish → Bearer 调用 wait → mock 直接 UPDATE runs.status=completed → 返回 200
- [ ] 12.2 SSE 端点：连接成功 → 发 pending → 30s 超时关闭

## 13. 文档

- [ ] 13.1 docs/api/external.md：完整调用示例（Bearer + HMAC 各一份）
- [ ] 13.2 占位行为标注：⚠ stream 端点 v0.1-alpha 暂返回 pending → timeout，Phase 6 完整实现
