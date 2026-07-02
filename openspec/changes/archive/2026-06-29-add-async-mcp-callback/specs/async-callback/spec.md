# Spec Delta: async-callback

## ADDED Requirements

### Requirement: ref_token JWT 实现

系统 SHALL 在 `internal/agent/callback/ref_token.go` 提供 ref_token 签发与验签函数，使用 HS256 算法、JWT_SECRET 共享密钥、24h TTL。

#### Scenario: 签发

- **WHEN** Worker 调用某 MCP 工具且配置 `callback_enabled=true`
- **THEN** 调 `SignRefToken(secret, claims, 24h)` 生成 ref_token
- **AND** claims 含 `thread_id, run_id, tool_call_id, mcp_server, tool_name, iat, exp`
- **AND** 算法 HS256

#### Scenario: 验签

- **WHEN** Gateway 收到 callback 请求
- **THEN** 调 `VerifyRefToken(secret, token)` 验签
- **AND** 失败时返回 401 `ref_token_invalid`

#### Scenario: 过期

- **WHEN** ref_token 已过 exp
- **THEN** VerifyRefToken 返回错误（含 ErrExpired 标识）
- **AND** Gateway 返回 401 `ref_token_expired`

#### Scenario: 路径一致性

- **WHEN** claims.ThreadID ≠ URL `thread_id` 或 claims.RunID ≠ URL `run_id`
- **THEN** 返回 400 `ref_token_mismatch`

### Requirement: Worker 端 callback URL 注入

系统 SHALL 在 Worker 调用 MCP 工具前检查工具配置，若 `callback_enabled=true` 则在工具参数中注入 callback URL（含 ref_token）。

#### Scenario: 检测 callback_enabled

- **WHEN** Worker 准备调用 MCP 工具
- **AND** 对应 `mcp_servers.callback_enabled = TRUE` 且 `callback_param_name` 非空
- **THEN** 构造 callback URL：`{worker.callback_base_url}/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={signed}`
- **AND** 在工具参数中注入：`args[callback_param_name] = callback_url`

#### Scenario: 不启用 callback

- **WHEN** `callback_enabled = FALSE` 或 `callback_param_name` 为空
- **THEN** Worker 正常调用工具，不注入 callback URL
- **AND** 工具按同步方式返回结果

#### Scenario: callback_base_url 配置

- **GIVEN** `config.worker.callback_base_url` 必须配置
- **WHEN** Worker 启动且 callback_base_url 为空
- **THEN** 启动期 WARN（不阻塞启动，因为 callback 是可选能力）
- **AND** Worker 运行期若遇到 callback_enabled tool 且 base_url 为空 → fail run + error_message="callback_base_url_not_configured"

### Requirement: Callback HTTP 端点

系统 SHALL 提供 `POST /api/v1/callbacks/mcp/:thread_id/:run_id`，不经过 Authenticator，仅经过限流 + ref_token 验签，验签通过后构造 inject run。

#### Scenario: 路由组装

- **WHEN** Gateway 启动
- **THEN** 注册 `/api/v1/callbacks/mcp` 路由组，仅经过限流中间件
- **AND** SHALL NOT 经过 Authenticator（外部 MCP 无 AK/SK）

#### Scenario: 请求 body

- **WHEN** MCP server POST 该端点
- **THEN** body 是 JSON 工具结果
- **AND** Gateway 接受 `Content-Type: application/json`

#### Scenario: 重复回调命中 inflight

- **WHEN** 验签通过且 `SELECT 1 FROM runs WHERE thread_id=$1 AND metadata_json->>'tool_call_id'=$2 AND status IN ('pending','running')` 命中
- **THEN** 返回 409 `callback_already_inflight`
- **AND** metric `callback_duplicate_total{mcp_server}` +1

#### Scenario: 重复回调命中已处理

- **WHEN** 当前无 inflight，但 `SELECT 1 ... status='success'` 命中
- **THEN** 返回 200 + body `{status: "already_processed"}`
- **AND** 不创建新 inject run

#### Scenario: 历史失败时允许重试

- **WHEN** 当前无 inflight，且最近一次 run status ∈ {failed, cancelled, timeout}
- **THEN** 创建新 inject run（允许 MCP 重试驱动 Agent 重新处理）

#### Scenario: thread 不存在

- **WHEN** URL `thread_id` 在 `threads_meta` 或 `runs` 中不存在
- **THEN** 返回 404 `callback_target_thread_not_found`

### Requirement: inject run 构造

系统 SHALL 将 callback 转化为新 inject run 插入 `runs` 表，priority=10 高于普通 run，metadata 含 `source: "external_event"` 与 tool_call_id 字段。

#### Scenario: 字段填充

- **WHEN** 验签通过且去重通过
- **THEN** INSERT runs 行：
  - `run_id = "run-" + nanoid(12)`
  - `thread_id` 复用 URL 路径中的
  - `agent_id` 复用原 run 的 agent_id（SELECT FROM runs）
  - `status = "pending"`
  - `priority = 10`
  - `input_json` 含构造好的 external_event SystemMessage
  - `metadata_json = {"source":"external_event", "tool_call_id":"...", "mcp_server":"...", "tool_name":"..."}`
- **AND** metric `callback_received_total{mcp_server, tool_name}` +1

#### Scenario: external_event 消息格式

- **WHEN** 构造 SystemMessage
- **THEN** 内容形如：
```
<external_event tool_call_id="{tcid}" tool_name="{tname}" server="{server}">
{result_body_json}
</external_event>
```
- **AND** Message.Role = "system"
- **AND** Worker eino Resume 时此消息追加到对话历史末尾

### Requirement: thread 串行化保证

系统 SHALL 通过 Worker FetchAndLock 的 NOT EXISTS 子查询保证 inject run 不与原 thread 当前 running run 并发执行。

#### Scenario: 原 run 进行中

- **WHEN** Gateway 插入 inject run 时原 thread 已有 status='running' 的 run
- **THEN** Worker FetchAndLock 跳过此 inject run（不抢）
- **AND** inject run 在 pending 队列等待

#### Scenario: 原 run 完成后

- **WHEN** 原 run 进入终态后下一次 Worker 主循环
- **THEN** FetchAndLock 优先抢 inject run（priority=10 高于 0）
- **AND** Worker 抢到后 `runner.Resume(ctx, thread_id)` 续跑

#### Scenario: 跨 thread 并发不影响

- **WHEN** Thread A 有 inject run pending，Thread B 也有 普通 run pending
- **THEN** 两个 Worker 副本可同时各抢一个（不相互阻塞）

### Requirement: wait=true 同步等待

系统 SHALL 在 callback 请求 query `wait=true` 时阻塞等待 inject run 达到终态（最多 60s），便于 MCP server 同步调试场景。

#### Scenario: wait=true 命中

- **WHEN** query `wait=true`
- **THEN** Gateway 写 inject run 后轮询（v0.1 占位 200ms / Phase 6 后 Subscriber 实时唤醒）
- **AND** inject run 达到 {success, failed, cancelled} → 返回 200 + 完整 run 信息

#### Scenario: wait=true 超时

- **WHEN** 60s 内 inject run 仍未终态
- **THEN** 返回 504 `callback_wait_timeout`
- **AND** inject run 保留（不取消，Worker 继续处理）

#### Scenario: wait=false 默认

- **WHEN** 无 `wait` 或 `wait=false`
- **THEN** Gateway 立即返回 202 + body `{inject_run_id}`
- **AND** 不等待

### Requirement: Callback 指标

系统 SHALL 暴露以下 Prometheus 指标，便于诊断 callback 链路。

#### Scenario: 指标清单

- **WHEN** Gateway 启动且 callback handler 注册
- **THEN** 注册指标：
  - `callback_received_total{mcp_server, tool_name}` — 收到 callback 次数
  - `callback_invalid_total{reason}` — reason ∈ {token_invalid, token_expired, mismatch}
  - `callback_duplicate_total{mcp_server}` — 重复回调命中去重
  - `inject_run_latency_seconds` (Histogram) — callback 到达 → inject run 被抢走的延迟
- **AND** 通过 `/metrics` 暴露

### Requirement: 错误码

系统 SHALL 在 callback 子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** callback 端点错误
- **THEN** 错误码 ∈ 下列集合：
  - `ref_token_invalid` (401)
  - `ref_token_expired` (401)
  - `ref_token_mismatch` (400)
  - `callback_already_inflight` (409)
  - `callback_target_thread_not_found` (404)
  - `callback_wait_timeout` (504)
- **AND** 错误响应 body `{error, message, trace_id}`

### Requirement: callback_base_url 配置

系统 SHALL 在 `config.worker.callback_base_url` 提供 Worker 拼接 callback URL 时使用的 base URL，K8s 环境通过 Service / Ingress 域名注入。

#### Scenario: 配置项

- **WHEN** Worker 启动
- **THEN** 读 `config.worker.callback_base_url`
- **AND** 形如 `https://api.example.com` 或 `http://gateway.pheromoneai.svc.cluster.local:8080`

#### Scenario: 空值警告

- **WHEN** `callback_base_url` 为空且 Worker 没有 callback_enabled tool 注册
- **THEN** 启动期 WARN 不阻塞
- **AND** 运行期若遇 callback_enabled tool 且 base_url 空 → fail run + error_message=`callback_base_url_not_configured`
