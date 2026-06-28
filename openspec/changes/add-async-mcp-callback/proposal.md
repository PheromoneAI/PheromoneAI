# Change: 异步 MCP Callback 注入

## Why

`async-callback` spec 定义了异步 MCP 工具的回调机制：当某 MCP 工具被 Agent 调用且工具配置 `callback_enabled=true` 时，工具不立即返回结果，而是后台执行完成后 POST 一个回调 URL；Gateway 收到回调后注入一个 `external_event` SystemMessage 让 Agent 继续推理。

典型场景：
- 文章发布 → 触发后台审核 → 审核完成回调 → Agent 通知用户

本 proposal 实现：

1. Worker 调 MCP 工具时拼接 callback URL + ref_token（JWT）
2. Gateway 接收 `POST /api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token=...`
3. 验签 + 重复回调去重
4. 构造 external_event SystemMessage
5. 插入新 inject run（status=pending, priority=10, metadata.tool_call_id, input=external_event message）
6. Worker 抢 inject run → eino Resume 续跑

完成本 proposal 后 Phase 7 全部就绪，配合 Phase 4-6 可构建出"长任务异步审核"等典型场景。

## What Changes

- 新增 `internal/agent/callback/ref_token.go`：JWT 签发 / 验签
- 新增 Worker 端 MCP 工具调用拦截：检测 `callback_enabled=true` 时拼接 callback URL + ref_token
- 新增 Gateway callback handler：
  - `POST /api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token=...&wait=bool`
  - 不走 Authenticator（依赖 ref_token 验签）
  - 校验 + 去重 + 构造 external_event + INSERT inject run
- 新增 `external_event` 消息构造工具
- 新增 ref_token 24h 过期 + 路径一致性校验
- 新增 inject run priority=10（高于普通 pending=0）
- 新增 wait=true 同步等待 inject run 完成（最多 60s）
- 新增 4 个 Prometheus 指标

## Impact

- 影响 spec：`async-callback` ADDED Requirements（ref_token 实现细节、callback handler 路由、external_event 构造、wait 模式、重复回调去重 SQL）
- 影响代码：
  - 新建 `internal/agent/callback/ref_token.go`
  - 新建 `internal/agent/callback/external_event.go`
  - 新建 `internal/gateway/handler/callback_handler.go`
  - 新建 `internal/worker/mcp_callback.go`（Worker 拼接 callback URL）
  - 新建 `internal/store/pg/queries/runs_callback.sql`
  - 修改 `internal/gateway/server.go` 注册路由（注意：路由组不经过 Authenticator）

## Dependencies

- `add-schema-runs-and-runtime`（runs 表 + priority 字段 + metadata_json）
- `add-schema-agents`（mcp_servers.callback_enabled / callback_param_name）
- `add-crypto-and-jwt-utilities`（HS256 JWT 工具）
- `add-worker-with-eino`（Worker 调 MCP 工具点 + eino Resume）
- `add-plugin-registry`（MCP 配置加载）
- `add-gateway-sse-and-sandbox`（端到端跑通需要 Worker / Gateway 链路就绪）

## Non-goals

- 不实现 cancel 机制（`add-run-cancel-mechanism`）
- 不实现 sync MCP（已是默认行为，本 proposal 仅扩展 async）
- 不实现 callback 链式调用（一个 callback 触发另一个 callback；技术可行但不推荐）
- 不实现 callback 重试策略（依赖 MCP server 自重试）
- 不实现"Agent 主动撤回 callback 期待"（v0.2）
- 不实现 callback URL 的 IP / 域名校验（部署边界由 K8s ingress 控制）
- 不实现 callback body 大小限制单独配置（沿用 `bootstrap-http-server` 全局 MaxBodySize）
