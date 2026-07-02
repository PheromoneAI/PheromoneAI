# A2A HTTP API

Gateway 暴露的 A2A 协议端点。基址为 Gateway 外部 URL（如 `https://api.pheromoneai.example.com`）。所有端点挂在 Gateway 进程（端口 8081），鉴权由 `A2AAuth` 中间件统一处理。

## 鉴权

`A2AAuth` 中间件按序尝试以下凭证，任一通过即放行：

| 顺序 | 凭证 | 头 | 适用 |
|------|------|----|------|
| 1 | Service Token | `X-Service-Token: <jwt>` | 内部 Agent 间调用（Worker 的 a2a_call 工具） |
| 2 | Bearer | `Authorization: Bearer agt-*` | 外部 Agent 用 Bearer Token 调用 |
| 3 | HMAC | `X-Agent-Id` / `X-Timestamp` / `X-Nonce` / `X-Signature` | 外部 Agent 用 AK/SK 签名调用 |
| 4 | JWT | `Authorization: Bearer eyJ*` 或 cookie | 用户直接调用（如 Web 后台） |

Service Token 失败返回 401 `service_token_invalid`（或 `service_token_expired`）。验证通过后 ctx 写入 `caller_agent_id` / `caller_team_id`（Service Token 路径）或 `caller_user_id`（JWT 路径）。

## GET /agents/{agent_id}/.well-known/agent-card.json

获取目标 Agent 的 Agent Card。

- 鉴权：JWT 或 Service Token
- 可见性校验：
  - `public`：任意已认证调用方
  - `private`：调用方须在目标 Agent 所属 Team
- 已软删 → 404 `a2a_target_not_found`
- private 跨 Team → 403 `agent_not_visible`

**响应 200**：Agent Card JSON（见 [A2A 指南](./a2a-guide.md#agent-card)）。

```bash
curl -H "X-Service-Token: $SVC_TOKEN" \
  https://api.pheromoneai.example.com/agents/agent-xyz/.well-known/agent-card.json
```

## GET /a2a/agents

列出调用方可见的 Agent（同 Team 或 public），排除调用方自身。

- 鉴权：JWT / Service Token / Bearer / HMAC
- Query 参数（均可选）：
  - `skill`：按 skill 名精确过滤（匹配 card.skills[].name）
  - `keyword`：name 或 description 模糊匹配（ILIKE）
  - `input_mode` / `output_mode`：v0.1 接受但未过滤（预留）
- 上限 50 条，按 name 排序

**响应 200**：

```json
{"agents": [{"agent_id": "agent-xyz", "name": "翻译助手", "label": "中英互译", "card": {...}}]}
```

## POST /a2a/tasks/send

向目标 Agent 发起一个 A2A 任务（创建一个 pending run）。

- 鉴权：JWT / Service Token / Bearer / HMAC
- Body：

```json
{
  "agent_id": "agent-xyz",
  "message": "translate hello",
  "session_id": "a2a-session-abc123",
  "wait_mode": true,
  "webhook_url": "https://external.example.com/a2a-callback"
}
```

| 字段 | 必填 | 说明 |
|------|:---:|------|
| `agent_id` | 是 | 目标 Agent |
| `message` | 是 | 任务消息 |
| `session_id` | 否 | 复用 A2A 会话；缺省生成 `a2a-session-{base62}` |
| `wait_mode` | 否 | true=同步（调用方等待）；false=异步（external_event 回调）。默认 false |
| `webhook_url` | 否 | 外部异步回调 URL（仅 caller 为外部时生效） |

- 目标 Agent 须 `published` 且可见；否则 403 `a2a_target_disabled` / `agent_not_visible`
- `session_id` 非空时校验同 caller 拥有；不匹配 → 404 `a2a_session_not_found`
- 创建的 run 携带 `caller_agent_id` / `caller_run_id` / `a2a_session_id` / `a2a_wait_mode`（runs 表 0005 schema）

**响应 200**：

```json
{"task_id": "run-abc123", "status": "pending", "session_id": "a2a-session-abc123"}
```

## POST /a2a/tasks/get

查询 A2A 任务状态与结果。

- 鉴权：JWT / Service Token / Bearer / HMAC
- Body：`{"task_id": "run-abc123"}`
- 按 caller_agent_id 鉴权（调用方只能查自己发起的任务）；越权或不存在 → 404 `a2a_target_not_found`

**响应 200**：

```json
{
  "task_id": "run-abc123",
  "status": "success",
  "agent_id": "agent-xyz",
  "result": {"content": "你好"}
}
```

`status=failed` 时附 `error`（error_message）；非 success 时无 `result`。

## POST /a2a/tasks/cancel

取消一个 A2A 任务（复用 run cancel 状态机）。

- 鉴权：JWT / Service Token / Bearer / HMAC
- Body：`{"task_id": "run-abc123", "action": "interrupt"}`（action 可选，默认 `interrupt`）
- 调用方须为任务的 caller；越权 → 404
- run 已终态 → 409 `run_already_terminated`；已 interrupted → 202 幂等（不重复发 cancel 信号）

**响应 202**：

```json
{"task_id": "run-abc123", "status": "interrupted", "idempotent": false}
```

## 异步回调（external_event）

当 `wait_mode=false` 的 A2A 任务完成时，Worker 构造 `<external_event type="a2a_result">` 消息并注入调用方 Agent 的 thread（inject run，priority=10，`metadata_json.source=a2a_callback`）。调用方 Agent 的 eino Resume 把它追加到对话，继续推理。

消息格式：

```
<external_event type="a2a_result">
{"task_id":"run-abc123","agent_id":"agent-xyz","status":"success","result":{...},"session_id":"a2a-session-abc123"}
</external_event>
```

外部调用方（`caller_agent_id` 为空且 `webhook_url` 非空）的 webhook 通知由后续 cronjob/Worker 末段调度实现（v0.1 留接口）。
