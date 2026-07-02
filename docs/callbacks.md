# 异步 MCP Callback

异步 MCP 工具的回调机制：当 Agent 调用一个配置了 `callback_enabled=true` 的 MCP 工具时，工具不立即返回结果，而是后台执行完成后 POST 一个回调 URL；Gateway 收到回调后验签 ref_token → 去重 → 构造 `external_event` SystemMessage → 插入一个高优先级 inject run（priority=10）→ Worker 抢到后 eino Resume 续跑，让 Agent 看到异步结果继续推理。

典型场景：文章发布 → 触发后台审核 → 审核完成回调 → Agent 通知用户「审核已通过」。

## 端点

| 端点 | 进程 | 鉴权 | 用途 |
|------|------|------|------|
| `POST /api/v1/callbacks/mcp/:thread_id/:run_id` | gateway | **不挂 Authenticator**（仅 ref_token 验签 + 限流占位） | MCP server 回调注入 inject run |

> 该路由组**不经过** Bearer/HMAC Authenticator：外部 MCP server 通常是第三方服务，无法分发 AK/SK。ref_token（持有即证明来自 Worker 已注入的回调期待）是唯一凭证。限流由 `add-rate-limit-quota`（Phase 8）接入；v0.1 占位。

### 请求

```
POST /api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={jwt}&wait={bool}
Content-Type: application/json

{ ...MCP 工具异步结果 JSON... }
```

- `thread_id` / `run_id`（URL 路径）：原 run 的 thread 与 run_id（ref_token 必须绑定同一对，否则 `ref_token_mismatch`）。
- `ref_token`（query）：Worker 签发的 HS256 JWT（见下）。
- `wait`（query，可选，默认 `false`）：`true` 时同步等待 inject run 到终态（最多 60s）。
- body：MCP server 的异步结果 JSON。空 body 允许（fire-and-forget，注入 `null`）。

### 响应

| 状态码 | 含义 | body |
|--------|------|------|
| 202 | inject run 已创建（`wait=false` 默认） | `{"inject_run_id":"..."}` |
| 200 | `wait=true` 命中终态 | `{"inject_run_id":"...","status":"success","output":{...}}` |
| 200 | 重复回调且该 tool_call 已有成功 run | `{"status":"already_processed"}` |
| 400 | ref_token 与 URL 路径不一致 | `{"error":"ref_token_mismatch",...}` |
| 401 | ref_token 过期 | `{"error":"ref_token_expired",...}` |
| 401 | ref_token 签名/算法/类型非法 | `{"error":"ref_token_invalid",...}` |
| 404 | 原 run 不存在（thread 不存在） | `{"error":"callback_target_thread_not_found",...}` |
| 409 | 同 tool_call 已有 inflight run / 并发重复插入 | `{"error":"callback_already_inflight",...}` |
| 504 | `wait=true` 60s 未到终态（inject run 保留，Worker 继续处理） | `{"error":"callback_wait_timeout",...}` |

## ref_token

ref_token 是无状态 HS256 JWT，含完整回调绑定字段，Gateway 验签不查 DB/Redis（< 1ms，多副本无状态）。

- 算法：HS256，密钥为共享 `JWT_SECRET`（admin 签发 / gateway 验签 / worker 签发 ref_token 共用）。
- TTL：24h（覆盖 99% 长任务；超长任务由 MCP server 主动通知用户重发）。
- claims：

```json
{
  "type": "ref_token",
  "thread_id": "th-...",
  "run_id": "run-...",
  "tool_call_id": "tc-...",
  "mcp_server": "audit-svc",
  "tool_name": "audit_publish",
  "iss": "pheromoneai",
  "aud": ["pheromoneai-web"],
  "iat": ..., "exp": ...
}
```

- `type` 固定 `ref_token`，验签时拒绝其他类型（access/service token 不能当 ref_token 用）。
- token 一旦签发 24h 内无法撤回；dedup（409 inflight）是主要兜底。

## 去重

去重键是 `(thread_id, tool_call_id)`（不是 run_id——原 run 可能已结束，这是异步点）：

1. **inflight**：同 thread 内已有 `pending`/`running` 的 inject run → `409 callback_already_inflight`。
2. **already_processed**：同 thread 内已有 `success` 的 run → `200 {"status":"already_processed"}`，不建新 run。
3. **历史失败**：最近 run 为 `failed`/`cancelled`/`timeout` → 允许重试，创建新 inject run（避免 MCP 重试被静默丢弃）。

并发兜底：两个 gateway 副本并发收同一 callback 时，`SELECT` 通过后双 `INSERT` 由部分唯一索引 `uq_runs_thread_tool_call`（migration 0011）兜底——第二个 `INSERT` 触发 23505，映射为 `409 callback_already_inflight`。

## inject run

| 字段 | 值 |
|------|-----|
| `run_id` | `run-` + RandomBase62(12)（同普通 run） |
| `thread_id` | 复用原 run 的 thread（eino Resume 落在 prior checkpoint） |
| `assistant_id` | 原 run 的 agent_id（反查） |
| `status` | `pending` |
| `priority` | `10`（高于普通 run 的 0，Worker `ORDER BY priority DESC` 优先抢） |
| `source` | `api`（CHECK 约束无 `external_event` 值；区分信号在 metadata） |
| `input` | `[{"role":"system","content":"<external_event ...>...</external_event>"}]` |
| `metadata_json` | `{"source":"external_event","tool_call_id":"...","mcp_server":"...","tool_name":"...","callback_run_id":"..."}` |

thread 内串行：Worker `FetchAndLock` 的 `NOT EXISTS` 子查询确保 inject run 不与同 thread 当前 running run 并发；原 run 完成后才抢 inject run。

## external_event 消息格式

```xml
<external_event tool_call_id="{tcid}" tool_name="{tname}" server="{server}">
{result_body_json}
</external_event>
```

SystemMessage（`role=system`）——是平台主动注入的环境信息，非用户输入。Worker eino Resume 时追加到对话历史末尾，Agent 据此继续推理。

## 指标

| 指标 | 类型 | 标签 |
|------|------|------|
| `callback_received_total` | Counter | `mcp_server`, `tool_name`, `outcome`(accepted/already_processed) |
| `callback_invalid_total` | Counter | `reason`(token_invalid/token_expired/mismatch) |
| `callback_duplicate_total` | Counter | `mcp_server` |
| `inject_run_latency_seconds` | Histogram | `mcp_server`（callback 到达 → inject run 插入延迟） |

## curl 示例

```bash
# MCP server 完成异步任务后回调（wait=false 默认）
curl -X POST "https://api.pheromoneai.example.com/api/v1/callbacks/mcp/th-xxx/run-yyy?ref_token=eyJhbGciOiJIUzI1NiIs..." \
  -H "Content-Type: application/json" \
  -d '{"approved": true, "reviewer": "alice"}'
# → 202 {"inject_run_id":"run-zzz"}

# 同步等待（调试场景）
curl -X POST "https://api.pheromoneai.example.com/api/v1/callbacks/mcp/th-xxx/run-yyy?ref_token=...&wait=true" \
  -d '{"approved": true}'
# → 200 {"inject_run_id":"run-zzz","status":"success","output":{"content":"..."}}
```

## Worker 端注入（v0.1 范围）

Worker 调用 callback-enabled MCP 工具前，用 `internal/worker/mcp_callback.go` 的纯工具函数拼 callback URL + 签 ref_token + 注入工具参数：

- `BuildCallbackURL(base, threadID, runID, refToken)` → `{base}/api/v1/callbacks/mcp/{thread}/{run}?ref_token={token}`
- `InjectCallbackArg(args, callbackParamName, callbackURL)` → args 副本加 `{callback_param_name: callback_url}`（参数名默认 `callback_url`）
- `SignRefToken(signer, threadID, runID, toolCallID, mcpServer, toolName)` → 签 ref_token

> **v0.1 范围说明**：当前 eino-ext 锁定版本不含 MCP client 包，Worker 的 eino MCP 工具集成（`buildTools` 接入 MCP server → eino InvokableTool → 调用前注入 callback URL）作为独立后续 change 落地。本 change 提供完整的 Gateway 端到端（验签+去重+inject run+Worker Resume）+ Worker 侧纯工具函数 + runner hook 点；testcontainers 用模拟 callback POST 覆盖端到端。
