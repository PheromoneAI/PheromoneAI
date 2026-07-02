# Design Decisions

## Agent Card 缓存时机

| 触发 | 行为 |
|------|------|
| publish handler | 必更新 |
| PATCH handler 改 name / description | 更新 |
| PATCH 改 visibility | 更新（card 字段有 visibility） |
| PUT skills 关联 | 更新（card 字段有 skills） |
| PATCH tool_groups | 不更新（不在 card 字段） |

实现：Helper `MaybeRebuildAgentCard(ctx, store, agentID, changedFields)` 由各 handler 调用。

不实时同步：

- 提升性能：list 端点直接读 agent_card JSONB，不每次 JOIN skills
- 实时性可接受：card 更新延迟仅在 handler 内若干 ms

## Service Token vs API Token

| 维度 | API Token (Bearer) | Service Token |
|------|--------------------|----------------|
| 颁发 | 用户在 Web 创建 | Worker 启动 Agent run 时自动 |
| TTL | 永久 / 用户配置 | 1h（覆盖 run 寿命 + 余量） |
| 撤销 | 列表 + revoke | 不可撤销，TTL 兜底 |
| 携带 | Authorization: Bearer | X-Service-Token |
| caller_id | agent_id（同 token） | claims 中 agent_id + team_id |

Service Token 解决"Worker 调用 Gateway A2A 时如何鉴权"：

- 不能用用户 JWT（Worker 不在用户上下文）
- 不能用 Agent A 的 API Token（不一定有；Agent 在 Worker 内部不知道自己的 Bearer Token）
- Service Token 让 Worker 临时获得"我代表 Agent A 调用其他 Agent"的能力

签发：

```go
// Worker 在 Runner.Execute 启动时
token := SignServiceToken(secret, agent.ID, agent.TeamID, 1*time.Hour)
ctx = context.WithValue(ctx, "service_token", token)
```

注入 a2a_call 工具：

```go
req.Header.Set("X-Service-Token", token)
```

## same-Team session 限制

| 跨 Team session | 限制 |
|----------------|------|
| caller T1, target T2 (public) | 允许首次调用，但 session_id 仅 caller 可复用 |
| 复用 session_id | 不跨 caller 共享 — 同一 session 仅一个 caller |

实现：session 绑定 caller_agent_id：

```sql
SELECT thread_id FROM runs
WHERE a2a_session_id = $sid
  AND caller_agent_id = $caller
LIMIT 1
```

不命中 → 视为新 session（即使 a2a_session_id 存在）。

## thread_id vs a2a_session_id

| 字段 | 用途 |
|------|------|
| thread_id | eino 用，决定 checkpoint key |
| a2a_session_id | 业务用，便于查询所有 a2a 任务 |

简化：a2a_session_id 直接作为 thread_id（一一对应）。多了独立字段方便 SQL 过滤 `metadata_json->>'a2a_task'='true'` 之外的精确匹配。

## 同步等待 Pub/Sub 而非 Stream

| 通道 | 取舍 |
|------|------|
| Stream | 持久但单次唤醒不需要 |
| Pub/Sub | 即时，无消息持久化（错过即丢） |

a2a_call 工具在 SUBSCRIBE 之后做"先查一次 status"兜底：

```go
sub := redis.Subscribe(ctx, "run:" + taskID + ":status")
// 先查 status（防止 SUBSCRIBE 前 Worker 已完成）
status := store.GetRunStatus(ctx, taskID)
if isTerminal(status) {
    sub.Close()
    return getOutput(taskID)
}
// 等订阅消息
msg := <-sub.Channel()
return getOutput(taskID)
```

避免错过 Pub/Sub 消息。Worker 在 UPDATE status 后立即 PUBLISH（同事务后）。

## A2A 工具不可关闭

| 设计 | 取舍 |
|------|------|
| 注入到 Tool Group / Agent 可配置关闭 | 灵活但用户不会主动启用 |
| 固定注入 | 简化，A2A 是平台核心能力 |

**采纳**：固定注入，不进入 Tool Group 体系。Agent.tool_groups 配置不影响 a2a_call / discover_agents 是否启用。

未来若需要"禁用 A2A"，可通过 `Agent.a2a_enabled` 字段（v0.2）。

## 异步回调复用 external_event

`add-async-mcp-callback` 已实现 inject run 机制：

- MCP callback → Gateway 收 callback → INSERT inject run
- A2A 异步完成 → Worker 直接 INSERT inject run（不经过 Gateway HTTP）

差异：

| 来源 | 触发点 | inject 来源 |
|------|--------|-------------|
| MCP callback | Gateway HTTP 端点 | callback handler |
| A2A 异步 | Worker 完成 run | runner epilogue |

pheromoneai 内部 INSERT 不需要 HTTP（同一进程），直接调 store 即可。

`metadata.source` 区分：

- `external_event` （MCP）
- `a2a_callback` （A2A 异步）

## webhook_url 字段

spec 提到 a2a_call 异步模式可携带 webhook_url。这是给"外部调用方"用的（如外部系统调 /a2a/tasks/send 异步），让 Worker 完成后 POST webhook_url。

本 proposal 仅在 schema 层留 webhook_url 字段，Worker 完成时检查：

- caller_agent_id != null → 走 external_event 内部 inject
- caller_agent_id == null 且 webhook_url 非空 → POST webhook_url（同 MCP callback）

webhook 通知由 cronjob 或 Worker 末段调度（本 proposal 不实现，留接口）。

## A2A vs subagent task

spec 已对比清楚，本 proposal 不再讨论。Worker 加载工具时两者共存：

- Agent.subagent_enabled=true → 注入 task 工具
- 始终注入 a2a_call / discover_agents

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| google/a2a Go SDK | 协议简单，自实现 |
| protobuf for A2A | JSON 已够 |
| etcd / Consul 服务发现 | discover 用 PG 查询足够 |
