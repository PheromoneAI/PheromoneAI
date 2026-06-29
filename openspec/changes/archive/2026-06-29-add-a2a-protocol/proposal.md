# Change: A2A 协议（Agent 间发现与调用）

## Why

`a2a-protocol` spec 定义了 Agent 间发现与调用的完整协议：Agent Card、`discover_agents` 工具、`a2a_call` 工具（同步 + 异步）、A2A session（共享 thread_id + checkpoint）、private/public 可见性、service token 内部鉴权、external_event 异步回调。

本 proposal 实现：

1. Agent Card 自动生成（publish 时 + 配置更新时刷新 `agents.agent_card` JSONB）
2. `discover_agents` 工具与 `a2a_call` 工具（注入到每个 Agent 的工具列表）
3. Gateway A2A 端点路由组 `/a2a/*`
4. Agent service token 颁发与验签
5. Agent Card `.well-known` 公开端点
6. 同步等待：Redis Pub/Sub `run:{rid}:status`
7. 异步回调：复用 `add-async-mcp-callback` 的 inject run 机制
8. session_id 路由与 thread_id 复用

A2A 是 v0.1 MVP 范围内的核心差异化能力（参考 deepagents），完成本 proposal 即可演示"翻译 Agent 调审核 Agent"等场景。

## What Changes

- 新增 `agent_card` 自动生成器：
  - `internal/a2a/card.go`：BuildAgentCard(ctx, store, agent_id) → JSONB
  - publish handler 触发 + Agent 关键字段（name/description/skills/capabilities）变更触发
- 新增内置 A2A 工具：
  - `internal/a2a/tools/discover.go` — `discover_agents`
  - `internal/a2a/tools/call.go` — `a2a_call`
  - 这两个工具不在 ToolGroup 内（自动注入到每个 Agent，不可关闭）
- 新增 Gateway A2A 端点：
  - `GET /agents/{agent_id}/.well-known/agent-card.json`
  - `GET /a2a/agents`
  - `POST /a2a/tasks/send`
  - `POST /a2a/tasks/get`
  - `POST /a2a/tasks/cancel`
- 新增 Service Token：
  - Worker 启动时给每个 in-flight Agent 颁发短期 service token
  - Token 含 `caller_agent_id, team_id, exp(1h)`
  - 验签复用 JWT_SECRET（HS256）
- 同步等待实现：Redis `PUBLISH run:{rid}:status` + a2a_call 工具 SUBSCRIBE
- 异步回调实现：Worker 完成 a2a_wait_mode=false run 后构造 external_event inject run（复用 add-async-mcp-callback 流程）
- 5 个 Prometheus 指标

## Impact

- 影响 spec：`a2a-protocol` ADDED Requirements（Agent Card 生成时机、service token、tasks/send / get / cancel 装配、同步等待实现、external_event A2A 类型）
- 影响代码：
  - 新建 `internal/a2a/{card.go,tools/discover.go,tools/call.go,service_token.go}`
  - 新建 `internal/gateway/handler/a2a_handler.go`
  - 新建 `internal/store/pg/queries/a2a.sql`
  - 修改 `internal/worker/runner.go`：注入 A2A 工具
  - 修改 `internal/agent/credentials`：扩展 service token 签发
  - 修改 publish handler / PATCH handler：触发 BuildAgentCard

## Dependencies

- `add-schema-agents`（agents.agent_card / visibility / fallback 字段）
- `add-schema-runs-and-runtime`（runs.caller_agent_id / caller_run_id / a2a_session_id / a2a_wait_mode 字段）
- `add-crypto-and-jwt-utilities`（HS256 JWT for service token）
- `add-agent-crud-lifecycle`（publish handler hook）
- `add-plugin-registry`（工具注册框架）
- `add-worker-with-eino`（Worker eino runner）
- `add-streambridge-redis`（Pub/Sub 唤醒）
- `add-async-mcp-callback`（external_event inject run 复用）
- `add-run-cancel-mechanism`（cancel 端点行为）

## Non-goals

- 不实现 push notifications 能力（Agent Card 中 capabilities.pushNotifications=false）
- 不实现 A2A 协议跨平台联邦（v0.2 跨公司 A2A）
- 不实现 Agent Card 自定义模板（v0.1 固定字段）
- 不实现 A2A session 跨 Team 共享（同 spec：跨 Team 仅 public Agent 可见）
- 不实现复杂 A2A 路由策略（如负载均衡多副本 Agent，v0.2）
- 不实现 A2A streaming（每次调用 wait 后一次性返回结果）
- 不实现 A2A 调用链可视化 UI（仅监控指标）
