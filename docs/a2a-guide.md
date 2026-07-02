# A2A 协议指南（Agent 间发现与调用）

pheromoneai 的 A2A（Agent-to-Agent）协议让一个 Agent 在运行时发现并调用其他 Agent，实现"翻译 Agent 调审核 Agent"等多 Agent 协作场景。本指南面向 Agent 作者与平台运维，说明调用模式、同步/异步选择、session 复用与鉴权。

## 概览

A2A 由四个部件组成：

| 部件 | 位置 | 职责 |
|------|------|------|
| Agent Card | `internal/a2a/card.go` | Agent 的自描述 JSON（名称/技能/能力），写入 `agents.agent_card`，由 `.well-known` 端点暴露 |
| `discover_agents` 工具 | `internal/a2a/tools/discover.go` | 按可见性 + skill/keyword 查找可调用的 Agent |
| `a2a_call` 工具 | `internal/a2a/tools/call.go` | 调用目标 Agent（同步等待或异步回调） |
| Service Token | `internal/a2a/service_token.go` | Worker 签发的短期 JWT，让 Agent 的 a2a_call 鉴权到 Gateway |

两个工具由 Worker **固定注入**到每个 Agent 的工具列表（不属于 ToolGroup，不可关闭）——A2A 是平台核心能力。

## Agent Card

Agent Card 在以下时机自动刷新（写入 `agents.agent_card` JSONB）：

- publish 时（首次发布或重新发布）
- PATCH 修改 `name` / `description` / `visibility` 时
- （PUT skills 关联变更后，下次 publish/PATCH 或 `.well-known` 按需访问时刷新）

Card 字段（A2A 协议 v0.3.0）：

```json
{
  "name": "翻译助手",
  "description": "中英互译",
  "url": "https://gw.example.com/agents/agent-xxx/.well-known/agent-card.json",
  "provider": "pheromoneai",
  "visibility": "public",
  "team_id": "team-1",
  "capabilities": {"streaming": true, "pushNotifications": false},
  "skills": [{"name": "translation", "description": "...", "inputModes": ["text/plain","application/json"], "outputModes": ["text/plain","application/json"]}],
  "defaultInputModes": ["text/plain", "application/json"],
  "defaultOutputModes": ["text/plain", "application/json"],
  "securitySchemes": ["bearer", "aksk"],
  "protocolVersion": "0.3.0"
}
```

Card 重建是**尽力而为**：失败只 WARN 日志，保留旧 card，不阻塞 publish/PATCH 主流程。

## 可见性

| Agent 可见性 | 谁能看到/调用 |
|--------------|--------------|
| `public` | 平台任意已认证调用方（同 Team 或跨 Team） |
| `private` | 仅同 Team 的调用方 |

`discover_agents` 与 `/a2a/agents` 自动按调用方 Team 过滤；调用方自身始终被排除。

## 调用模式

### 同步调用（wait=true，默认）

`a2a_call(agent_id, message, session_id?, wait=true, timeout_seconds=300)`：

1. 工具通过 Service Token 调 Gateway `POST /a2a/tasks/send`，拿到 `task_id`
2. 先查一次目标 run 状态（防止 Worker 已完成 + SUBSCRIBE 漏消息）
3. 未终态 → SUBSCRIBE Redis `run:{task_id}:status` 频道
4. Worker 完成 run 后 PUBLISH 终态状态，唤醒等待者
5. 工具 `POST /a2a/tasks/get` 拿最终结果，返回 `{status, result?, error?}` 给 LLM
6. 超时 → 调 `/a2a/tasks/cancel` 后返回 `A2ATimeoutError`

适用场景：调用方需要立即拿到结果才能继续推理（如"翻译这段话"）。

### 异步调用（wait=false）

`a2a_call(agent_id, message, wait=false, webhook_url?)`：

1. 工具调 `POST /a2a/tasks/send` body `wait_mode=false`，立即返回 `{task_id, status: "pending"}`
2. 目标 Agent 的 run 完成后，Worker 构造 `<external_event type="a2a_result">` 消息
3. 通过 inject run 机制注入调用方的 thread（复用 `add-async-mcp-callback` 的 inject 流程）
4. 调用方 Agent 的 eino Resume 把 external_event 追加到对话，继续推理

适用场景：调用方不阻塞等待，可先做其他事（如"让审核 Agent 检查这份文档，我继续写下一节"）。

> 外部调用方（非 Agent，如外部系统调 `/a2a/tasks/send` 异步）可携带 `webhook_url`，Worker 完成后 POST webhook（v0.1 留接口，由后续 cronjob/Worker 末段调度）。

### 选择建议

| 场景 | 模式 |
|------|------|
| 调用方依赖结果才能继续 | 同步 |
| 目标任务可能很久（分钟级） | 异步（避免占用调用方的 run 预算） |
| 调用方想并行处理多个子任务 | 异步 |

## Session 复用

`a2a_call` 的 `session_id` 复用一次 A2A 对话上下文：

- 首次调用不传 → Gateway 生成 `a2a-session-{base62(12)}`
- 后续调用传同一个 `session_id` → 复用同一 thread_id（eino checkpoint 续上下文）
- **同 caller 唯一**：session 绑定 caller_agent_id，跨 caller 不共享（同一 session 仅一个 caller）

`a2a_session_id` 即 `thread_id`（一一对应），便于 SQL 过滤某个 A2A 会话的所有 run。

## Service Token 鉴权

Worker 启动每个 Agent run 时签发 1h Service Token（HS256 JWT，含 `agent_id` + `team_id`，Type=`service`）。a2a_call 工具以 `X-Service-Token` 头携带它调 Gateway。

```
Worker (签发) --X-Service-Token--> Gateway (验签) --> ctx 写 caller_agent_id / caller_team_id
```

Service Token 与用户 JWT / Bearer / HMAC 共享 JWT_SECRET，但 Type claim 隔离域（access/service/ref_token 互不通用）。Gateway 的 A2AAuth 中间件按序尝试：Service Token → 外部 Bearer/HMAC → 用户 JWT。

## 错误码

| 错误码 | HTTP | 含义 |
|--------|------|------|
| `agent_not_visible` | 403 | private Agent 跨 Team 调用 |
| `a2a_target_disabled` | 403 | 目标 Agent 非 published（draft/disabled/archived） |
| `a2a_target_not_found` | 404 | 目标 Agent/任务不存在或无权访问 |
| `a2a_session_not_found` | 404 | session_id 不属于调用方 |
| `a2a_timeout` | 504 | 同步调用超时 |
| `service_token_invalid` | 401 | Service Token 签名/类型/iss/aud 校验失败 |
| `service_token_expired` | 401 | Service Token 过期 |

## 监控指标

| 指标 | 类型 | 标签 |
|------|------|------|
| `a2a_tasks_total` | Counter | caller_agent, target_agent, wait_mode, status |
| `a2a_task_duration_seconds` | Histogram | target_agent |
| `a2a_call_latency_seconds` | Histogram | wait_mode |
| `a2a_discover_calls_total` | Counter | caller_agent |
| `a2a_session_active` | Gauge | — |

`caller_agent` / `target_agent` 用 agent_id（高基数，监控接受；Agent 数 > 1000 考虑下放到日志）。
