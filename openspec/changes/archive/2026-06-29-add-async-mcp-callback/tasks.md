# Tasks

## 1. ref_token JWT 工具

- [x] 1.1 `internal/agent/callback/ref_token.go`：
```go
type RefTokenClaims struct {
    ThreadID    string `json:"thread_id"`
    RunID       string `json:"run_id"`
    ToolCallID  string `json:"tool_call_id"`
    MCPServer   string `json:"mcp_server"`
    ToolName    string `json:"tool_name"`
    jwt.RegisteredClaims
}

func SignRefToken(secret []byte, claims RefTokenClaims, ttl time.Duration) (string, error)
func VerifyRefToken(secret []byte, token string) (*RefTokenClaims, error)
```
- [x] 1.2 HS256 算法（与 JWT_SECRET 共用）
- [x] 1.3 默认 TTL 24h
- [x] 1.4 过期校验通过 `RegisteredClaims.ExpiresAt`

## 2. Worker 端拼接 callback URL

- [x] 2.1 `internal/worker/mcp_callback.go`：
- [x] 2.2 在调用 MCP 工具前 inspect 工具配置：
  - `mcp_servers.callback_enabled == true` 且 `callback_param_name` 非空
- [x] 2.3 构造 callback URL：
  - 模板：`{gateway_base_url}/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={token}`
  - gateway_base_url 从 config 读取
- [x] 2.4 把 callback URL 作为工具参数注入：
  - 在 Tool args 中加 `{callback_param_name: callback_url}`
  - 不修改 SOUL / 不污染 Agent 配置
- [x] 2.5 Worker config `worker.callback_base_url`（默认值由 K8s service DNS）

## 3. external_event 消息构造

- [x] 3.1 `internal/agent/callback/external_event.go`：
```go
func BuildExternalEventMessage(toolCallID, toolName, mcpServer string, resultJSON []byte) schema.Message {
    text := fmt.Sprintf(`<external_event tool_call_id="%s" tool_name="%s" server="%s">
%s
</external_event>`, toolCallID, toolName, mcpServer, string(resultJSON))
    return schema.Message{
        Role:    schema.SystemRole,
        Content: text,
    }
}
```
- [x] 3.2 SystemMessage 通过 eino state 追加到对话历史

## 4. Callback handler

- [x] 4.1 `internal/gateway/handler/callback_handler.go`：
- [x] 4.2 `POST /api/v1/callbacks/mcp/:thread_id/:run_id`：
  - 不经过 Authenticator（公开端点 + ref_token 验签）
  - 经过限流中间件（防止滥用）
  - 解析 query `ref_token` + `wait`（bool）
- [x] 4.3 流程：
  1. VerifyRefToken → 失败 401 ref_token_invalid / ref_token_expired
  2. claims.ThreadID == URL thread_id 且 claims.RunID == URL run_id 否则 400 ref_token_mismatch
  3. 重复检查 SQL：
```sql
SELECT 1 FROM runs
WHERE thread_id = $1
  AND metadata_json->>'tool_call_id' = $2
  AND status IN ('pending', 'running')
LIMIT 1
```
  - 命中 → 409 callback_already_inflight
  - 未命中但历史已成功执行 → 200 `{status: "already_processed"}`
  - 这里"历史已成功"判定：
```sql
SELECT 1 FROM runs
WHERE thread_id = $1
  AND metadata_json->>'tool_call_id' = $2
  AND status = 'success'
LIMIT 1
```
  4. 读取 callback body（JSON）
  5. 构造 external_event 消息
  6. INSERT inject run：
     - run_id = `"run-" + nanoid(12)`
     - thread_id 复用
     - agent_id 复用（查原 run 的 agent_id）
     - status='pending', priority=10
     - input_json = 含 external_event SystemMessage
     - metadata_json = `{source:"external_event", tool_call_id, mcp_server, tool_name}`
  7. wait=true → 阻塞轮询 inject run 直到完成（最多 60s）
  8. 默认返回 202 + `{inject_run_id}`

## 5. wait=true 轮询

- [x] 5.1 简单轮询每 200ms 查 status：
  - status ∈ {success, failed, cancelled} → 返回 200 + 该 run 完整信息
  - 60s 超时 → 504 callback_wait_timeout（inject run 仍可能继续，不取消）
- [x] 5.2 Phase 6 后可升级为 Subscriber 实时唤醒（同 `RunWait`）
- [x] 5.3 wait 仅用于 MCP server 调试 / 同步场景，生产 async 流程使用 wait=false

## 6. 不鉴权但限流

- [x] 6.1 `/api/v1/callbacks/mcp/*` 路由组：
  - 仅经过限流中间件（按 IP / ref_token 限流）
  - 不经过 Authenticator
- [x] 6.2 限流策略由 `add-rate-limit-quota` 提供（v0.1 占位）

## 7. 错误码

- [x] 7.1 错误码：
  - `ref_token_invalid` (401)
  - `ref_token_expired` (401)
  - `ref_token_mismatch` (400)
  - `callback_already_inflight` (409)
  - `callback_target_thread_not_found` (404)
  - `callback_wait_timeout` (504)

## 8. 指标

- [x] 8.1 `callback_received_total{mcp_server, tool_name}` (Counter)
- [x] 8.2 `callback_invalid_total{reason}` (Counter)：reason ∈ {token_invalid, token_expired, mismatch}
- [x] 8.3 `callback_duplicate_total{mcp_server}` (Counter)
- [x] 8.4 `inject_run_latency_seconds` (Histogram)：callback 到达 → inject run 被抢走的延迟

## 9. SQL 查询

- [x] 9.1 `internal/store/pg/queries/runs_callback.sql`：
  - `FindRunByToolCallID(thread_id, tool_call_id, statuses) → run_id?`
  - `InsertInjectRun(run_id, thread_id, agent_id, input_json, metadata_json, priority)` — status=pending
  - `GetInjectRunStatus(run_id) → row`

## 10. inject run 抢任务兼容性

- [x] 10.1 `add-worker-with-eino` 的 FetchAndLock 已用 `ORDER BY priority DESC, created_at`
- [x] 10.2 priority=10 让 inject run 优先抢到（外部新请求 priority=0）
- [x] 10.3 NOT EXISTS 子查询确保原 thread 当前 run 完成后才抢 inject run（thread 内串行）

## 11. 测试

- [x] 11.1 `ref_token_test.go`：sign → verify → 过期 → 失败
- [x] 11.2 `external_event_test.go`：消息字符串完整
- [x] 11.3 `callback_handler_test.go`：
  - 合法 callback → 200 + inject run id
  - 重复 callback → 409
  - ref_token mismatch → 400
  - thread 不存在 → 404
  - wait=true 命中 → 200
  - wait=true 超时 → 504

## 12. 集成测试

- [x] 12.1 testcontainers PG + Redis + Worker：
  - mock MCP server，返回 callback_enabled tool
  - Worker 调 tool → 模拟 callback POST → Gateway 写 inject run → Worker 抢 → eino Resume

## 13. 文档

- [x] 13.1 docs/mcp-async-callback.md：MCP server 端如何接收 callback URL + 回调时机
- [x] 13.2 docs/api/callbacks.md：callback 端点 spec + ref_token 格式

---

## 落地偏差（以现有代码/schema 为准）

1. **handler 落点**（§4.1）：tasks 写 `internal/gateway/handler/callback_handler.go` → 实际 `internal/agent/externalapi/handler/callback.go`。`internal/gateway/handler` 目录不存在（只有 `internal/gateway/sse`）；cancel.go 在 externalapi/handler 是直接模板，同 `Handler` struct 复用需同包。路由挂载在 `cmd/gateway/main.go` 的 mount 闭包（非 `internal/gateway/server.go`，该文件不存在）。
2. **source 值**（§4.3 / spec inject run 字段填充）：tasks 写 `source:"external_event"` 实际是 **metadata_json.source** 值（design.md line 80 表格明确）。`runs.source` CHECK 约束（0005）= `web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka`，**无 `external_event`**。所以 `runs.source='api'`（复用 `run.SourceAPI`），区分信号在 `metadata_json.source="external_event"`。**无 CHECK migration**。
3. **MCP scope（Decision B2）**（§2）：tasks §2「Worker 调 MCP 工具前注入 callback URL」落**纯工具函数**（`internal/worker/mcp_callback.go` 的 `BuildCallbackURL`/`InjectCallbackArg`/`SignRefToken`）+ runner `SetCallbackConfig` hook 点 + 单测，**非完整 eino MCP client 集成**。原因：当前锁定 eino-ext commit（v0.0.0-20260422）**不含** `components/tool/mcp` 包（只有 mcp.md 教程指向更新版本），mark3labs/mcp-go 未引入；B1 需升 eino-ext（联动 model/openai/claude/qwen 三子包版本，破坏 phase6 锁定）+ 引新依赖 + 实现 transport + 解决 tool_call_id 来源。MCP client runtime 作为独立后续 change。Gateway 端到端（验签+去重+inject run+Worker Resume）是真正交付物，testcontainers 模拟 callback POST 覆盖。
4. **列名**（§4.3 / §9.1）：tasks 写 `input_json` → 实际列 `input`（0005 line 32）；`agent_id` → 实际 `assistant_id`（0005 line 28）。`InsertInjectRun` 绑 `assistant_id`。
5. **run_id 生成**（§4.3）：tasks 写 `nanoid(12)` → 实际 `crypto.RandomBase62(12)`（creator.go `idGen`，复用 `Creator.CreateInjectRun`）。
6. **migration 0011**（§9 / §10）：tasks 假设 0005 提供 GIN 索引，实际 0005 只有 COMMENT。0011 新加：① `ix_runs_metadata_tool_call` GIN 索引（加速去重查询）；② `uq_runs_thread_tool_call` 部分唯一表达式索引（双 gateway 副本并发收同一 callback 的竞态兜底，23505→`ErrCallbackAlreadyInflight`）。无 CHECK/列变更。
7. **限流**（§6.2）：v0.1 占位（`RegisterCallback` 内 TODO 注释，Phase 8 `add-rate-limit-quota` 接入），同现有 `Register` 惯例。
8. **路由仅 gateway**（§6.1）：callback 路由**只在 gateway 挂**，不挂 admin（ARCHITECTURE §2 admin 表无 callback 行，仅 gateway 表 line 116 有）。
9. **tool_call_id 来源**（开放问题）：B2 下 ref_token 的 `ToolCallID` 由 Worker 预生成传入（eino 框架在调 tool 前分配 tool_call_id，工具层拿不到）。handler 不拒绝空 ToolCallID（去重键为 thread_id+tool_call_id，空 tool_call_id 时退化为 thread_id 维度去重——MCP client proposal 落地时再定预生成 vs 框架拿）。
10. **文档路径**（§13.2）：tasks 写 `docs/api/callbacks.md` → 实际 `docs/callbacks.md`（现有 docs 平铺惯例：cancel.md / mcp-integration.md 同级，无 docs/api/ 子目录）。

