# MCP Server 异步回调约定

本文档面向 **MCP server 实现者**：当 pheromoneai 把一个 MCP 工具配置为 `callback_enabled=true` 时，MCP server 应如何接收 callback URL、何时回调。

## 触发条件

pheromoneai 在 admin 端注册 MCP server 时（`POST /api/mcp-servers`，平台 Admin）配置：

| 字段 | 类型 | 说明 |
|------|------|------|
| `callback_enabled` | bool | `true` 时该 server 的工具走异步回调模式 |
| `callback_param_name` | string? | 工具参数中接收 callback URL 的 key，默认 `callback_url` |

agent 关联该 MCP server 后（`PUT /api/teams/:tid/agents/:name/mcp-servers`），Worker 调用其工具时会：

1. 签一个 24h TTL 的 ref_token（HS256 JWT，绑定 `thread_id`/`run_id`/`tool_call_id`/`mcp_server`/`tool_name`）。
2. 拼 callback URL：`{gateway_base_url}/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={token}`。
3. 在工具调用参数中注入 `{callback_param_name: callback_url}`（参数名取 `callback_param_name`，空则 `callback_url`）。

## MCP server 端职责

MCP server 看到工具参数中有 `callback_url`（或自定义参数名）时：

1. **启动后台任务**处理实际工作（如审核、发布、检索长流程）。
2. **立即返回工具调用结果**（如 `{"task_id":"...", "status":"submitted"}`）——让 Agent 知道任务已提交，不要阻塞等待。
3. **任务完成后 POST callback_url**，body 为最终结果 JSON：

```http
POST {callback_url} HTTP/1.1
Content-Type: application/json

{"approved": true, "reviewer": "alice", "comment": "..."}
```

整个过程对 Agent 透明：Agent 只看到工具立即返回 + 后续一条 `external_event` 系统消息。

## 回调时机

- **任务成功**：POST 最终结果。pheromoneai 注入 inject run，Agent 看到结果继续推理。
- **任务失败**：仍 POST（body 带 error 信息）。pheromoneai 同样注入 inject run，Agent 可决定重试或告知用户。
- **不要在任务进行中频繁回调**：每次回调都注入一个 inject run 触发一次推理。如需进度通知，合并到最终结果一次回调。

## 重复回调与去重

pheromoneai 按 `(thread_id, tool_call_id)` 去重：

- 同一 tool_call 的回调在 inject run 仍 `pending`/`running` 时再次到达 → `409 callback_already_inflight`（**不要重试**，等当前 inject run 处理完）。
- 同一 tool_call 已有 `success` run 后再回调 → `200 {"status":"already_processed"}`（幂等，不重复处理）。
- 最近 run 为 `failed`/`cancelled` → 允许重试，创建新 inject run。

**建议**：MCP server 收到 `409` 时退避重试（如 30s 后）；收到 `2xx` 视为送达成功，不再重试。ref_token 24h 有效，超时后回调会得到 `401 ref_token_expired`，此时需用户重新触发。

## 响应码速查

| 状态码 | 含义 | MCP server 动作 |
|--------|------|-----------------|
| 202 | inject run 已创建 | 送达成功，停止重试 |
| 200 | wait=true 命中 / already_processed | 送达成功，停止重试 |
| 409 | inflight | 退避重试（30s+） |
| 401 | ref_token 过期/非法 | 停止重试，需用户重新触发 |
| 404 | 原 run 不存在 | 停止重试（run 已被清理/取消） |
| 504 | wait 超时（仅 wait=true） | inject run 仍在处理，停止重试 |

## 安全说明

- callback 端点**不要求** MCP server 持有 AK/SK——ref_token 即凭证。
- ref_token 由 Worker 签发，含完整绑定字段，24h 内无法撤回。泄露的 ref_token 仅能回调其绑定的那个 tool_call（去重限制单次有效处理）。
- 限流（Phase 8 接入）按 IP / ref_token 限流防滥用。
- 不要在 callback body 中放敏感凭证；body 会作为 `external_event` 注入 Agent 对话历史。
