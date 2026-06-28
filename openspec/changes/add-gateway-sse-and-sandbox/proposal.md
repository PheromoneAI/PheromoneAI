# Change: Gateway SSE 出口与沙盒端点

## Why

经过 `add-agent-external-api` 与 `add-streambridge-redis` + `add-worker-with-eino`，Gateway 已写 runs、Worker 已执行 + 推 Redis Stream。本 proposal 接通最后一段：

1. 真实的 SSE 端点（替换 `add-agent-external-api` 的占位实现）：订阅 Redis → 转 SSE → 心跳保活 → 处理 `Last-Event-ID` 重连
2. `wait` 端点改用 Redis Pub/Sub 实时唤醒（替换轮询）
3. 沙盒端点 `POST /api/agents/{name}/sandbox/runs/stream` —— JWT 鉴权、metadata.sandbox=true、独立 thread 前缀、跳过配额
4. 内部 join 端点 `GET /api/threads/{tid}/runs/{rid}/join` —— 提供给 Web 前端读取已有 run 实时事件（用于刷新页面恢复）

完成本 proposal 后**端到端跑通**："沙盒第一个 Agent 对话" 是 MVP 关键里程碑（见 HANDOFF.md ★ 标注）。

## What Changes

- 重写 `add-agent-external-api` 的 `RunStream` / `RunWait`：
  - `RunStream`：写 runs → SSE 流转发 Redis Stream → 心跳 → end 关闭
  - `RunWait`：写 runs → SUBSCRIBE `run:{rid}:notify` 监听 status="ended" → 返回结果
- 新增沙盒端点 `POST /api/agents/{name}/sandbox/runs/stream`：
  - JWT 鉴权 + `RequireAgentRole("admin","write")`
  - thread_id 自动 `sandbox-{agent_id}-{user_id}-{nanoid(8)}`
  - metadata_json.sandbox=true
  - status 校验跳过（draft / disabled 都可）
- 新增内部 join 端点 `GET /api/threads/{tid}/runs/{rid}/join`：
  - JWT 鉴权 + `RequireAgentRole("admin","write","read")` 经 agent_id 反查
  - 用 `Last-Event-ID` 续传
- 新增 `internal/gateway/sse/handler.go`：SSE 转发通用逻辑
- 410 错误码：`event_log_expired` (lastEventID 超 1 小时)

## Impact

- 影响 spec：
  - `agent-platform` MODIFIED Requirements（外部 `runs/stream` 与 `runs/wait` 占位行为升级为完整实现；新增沙盒端点；新增内部 join 端点）
  - `redis-streambridge` ADDED Requirements（SSE 转发 handler 与 Subscriber 调用契约、心跳频率、410 行为）
- 影响代码：
  - 新建 `internal/gateway/sse/handler.go`（通用 SSE 转发逻辑）
  - 新建 `internal/gateway/handler/sandbox_handler.go`
  - 新建 `internal/gateway/handler/thread_handler.go`（join）
  - 修改 `internal/gateway/handler/external_api_handler.go`（替换占位 stream/wait）
  - 修改 `internal/gateway/server.go` 注册路由

## Dependencies

- `add-streambridge-redis`（Subscriber + FormatSSEFrame）
- `add-agent-external-api`（占位实现已存在）
- `add-agent-credentials`（外部认证已实现）
- `add-rbac-middleware`（RequireAgentRole）
- `add-worker-with-eino`（Worker 推事件源头）
- `add-schema-runs-and-runtime`（threads_meta / thread_data 表）

## Non-goals

- 不实现 Worker 执行（已由 add-worker-with-eino）
- 不实现取消 HTTP 入口（add-run-cancel-mechanism）
- 不实现 thread CRUD 完整 API（v0.1 仅 join + 沙盒 thread 自动创建；完整 CRUD v0.2）
- 不实现配额校验（add-rate-limit-quota）
- 不实现 thread_data 内容持久化（仅 thread_id 串联，Worker 不写 thread_data 在本阶段）
- 不实现 SSE 多 client 并发去重（每客户端独立订阅）
- 不实现 WebSocket（SSE 已够）
