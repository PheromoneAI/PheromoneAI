# Tasks

## 1. Agent Card 生成

- [ ] 1.1 `internal/a2a/card.go`：
```go
type AgentCard struct {
    Name                string             `json:"name"`
    Description         string             `json:"description"`
    URL                 string             `json:"url"`
    Provider            string             `json:"provider"`
    Visibility          string             `json:"visibility"`
    TeamID              string             `json:"team_id"`
    Capabilities        Capabilities       `json:"capabilities"`
    Skills              []SkillDescriptor  `json:"skills"`
    DefaultInputModes   []string           `json:"defaultInputModes"`
    DefaultOutputModes  []string           `json:"defaultOutputModes"`
    SecuritySchemes     []string           `json:"securitySchemes"`
    ProtocolVersion     string             `json:"protocolVersion"`
}

func BuildAgentCard(ctx, store, agentID) (json.RawMessage, error)
```
- [ ] 1.2 字段填充：
  - `capabilities`: `{streaming: true, pushNotifications: false}`
  - `defaultInputModes`: `["text/plain", "application/json"]`
  - `defaultOutputModes`: `["text/plain", "application/json"]`
  - `securitySchemes`: `["bearer", "aksk"]`
  - `protocolVersion`: `"0.3.0"`
  - `url`: `{gateway_base_url}/agents/{agent_id}/.well-known/agent-card.json`
- [ ] 1.3 触发：
  - publish handler 调 `BuildAgentCard` + UPDATE agents.agent_card
  - PATCH handler 改 name / description / skills / capabilities 字段时调
- [ ] 1.4 失败：WARN + 留旧 agent_card（不阻塞主流程）

## 2. .well-known 端点

- [ ] 2.1 `GET /agents/{agent_id}/.well-known/agent-card.json`：
  - JWT 鉴权
  - 校验可见性：
    - public：任意已登录用户
    - private：调用方在同 Team
  - 不在同 Team 且非 public → 403 `agent_not_visible`
  - 已软删 → 404
  - 返回 agents.agent_card JSONB

## 3. 内部 A2A 工具：discover_agents

- [ ] 3.1 `internal/a2a/tools/discover.go`：
  - 实现 eino `tool.InvokableTool`
  - 参数 `skill?, input_mode?, output_mode?, keyword?`
  - 从 ctx 取 caller_agent_id + caller_team_id（由 Worker 启动 Agent 时注入）
- [ ] 3.2 SQL：
```sql
SELECT agent_id, name, description, agent_card
FROM agents
WHERE status = 'published'
  AND agent_id != $caller_agent_id
  AND deleted_at IS NULL
  AND (team_id = $caller_team_id OR visibility = 'public')
  AND ($skill IS NULL
       OR agent_card->'skills' @> jsonb_build_array(jsonb_build_object('name', $skill)))
  AND ($keyword IS NULL
       OR LOWER(name) LIKE LOWER('%' || $keyword || '%')
       OR LOWER(description) LIKE LOWER('%' || $keyword || '%'))
ORDER BY name
LIMIT 50
```
- [ ] 3.3 返回脱敏 Agent Card 数组
- [ ] 3.4 metric `a2a_discover_calls_total{caller_agent}` +1

## 4. 内部 A2A 工具：a2a_call

- [ ] 4.1 `internal/a2a/tools/call.go`：
  - 参数 `agent_id, message, session_id?, wait?, timeout_seconds?, webhook_url?`
  - 默认 wait=true, timeout=300
- [ ] 4.2 同步流程：
  - 调 POST `/a2a/tasks/send`（内部走 Service Token）
  - 拿 task_id
  - SELECT runs status 一次（可能已 success）
  - 未终态 → SUBSCRIBE `run:{task_id}:status`
  - 收到 success / failed / cancelled 信号后 SELECT 拿 output
  - 超时 → 调 `/a2a/tasks/cancel` 后抛 A2ATimeoutError
  - 返回 `{status, result?, error?}` 给 LLM
- [ ] 4.3 异步流程：
  - 调 POST `/a2a/tasks/send` body `wait_mode=false, webhook_url?`
  - 立即返回 `{task_id, status: "pending"}` 给 LLM

## 5. Service Token

- [ ] 5.1 `internal/a2a/service_token.go`：
```go
type ServiceTokenClaims struct {
    AgentID    string `json:"agent_id"`
    TeamID     string `json:"team_id"`
    jwt.RegisteredClaims
}

func SignServiceToken(secret []byte, agentID, teamID string, ttl time.Duration) (string, error)
func VerifyServiceToken(secret []byte, token string) (*ServiceTokenClaims, error)
```
- [ ] 5.2 Worker 启动 Agent run 时签发 service token（exp = run 启动 + 1h）
- [ ] 5.3 token 通过 ctx 传给 a2a_call 工具（http header `X-Service-Token`）
- [ ] 5.4 Gateway A2A 端点验签 → ctx 写 caller_agent_id / caller_team_id

## 6. Gateway A2A 端点

- [ ] 6.1 `internal/gateway/handler/a2a_handler.go`：
- [ ] 6.2 `POST /a2a/tasks/send`：
  - 鉴权：JWT or Service Token or 外部 Bearer / HMAC（同 add-agent-credentials Authenticator 扩展，新增 ServiceTokenAuth）
  - body `{agent_id, message, session_id?, wait_mode, webhook_url?}`
  - 解析 caller 身份：
    - service token → caller_agent_id from claims
    - 外部 AK/SK / Bearer → caller_agent_id from token's agent_id
    - JWT 内部 → caller_agent_id = null（用户直接调用）
  - 校验目标 Agent status=published、可见性允许
  - session_id 处理：
    - None → 生成 `a2a-session-{nanoid(12)}`
    - 非 None → 校验同 caller 拥有的历史 session（thread_id 复用）
  - INSERT runs：
    - thread_id = a2a_session_id
    - caller_agent_id / caller_run_id（service token 携带）/ a2a_session_id / a2a_wait_mode
    - metadata_json `{a2a_task: true}`
    - input_json 含 message
  - 返回 `{task_id (= run_id), status: "pending", session_id}`

- [ ] 6.3 `POST /a2a/tasks/get`：
  - body `{task_id}`
  - SELECT runs 返回 status / output / error
  - 不在调用方权限范围 → 404

- [ ] 6.4 `POST /a2a/tasks/cancel`：
  - body `{task_id, action?}`
  - 复用 add-run-cancel-mechanism 的 cancelRun helper

- [ ] 6.5 `GET /a2a/agents`：
  - 同 discover_agents SQL，但 query 参数同名
  - 用 JWT 鉴权（含 service token），返回可见 Agent 列表

## 7. 同步等待实现

- [ ] 7.1 Worker 在 UPDATE runs status 终态后 SHALL 同时 `PUBLISH run:{rid}:status "<status>"`
- [ ] 7.2 a2a_call 工具内部 SUBSCRIBE 该频道
- [ ] 7.3 选 Pub/Sub 而非 Stream：单次唤醒、无需历史

## 8. 异步回调机制

- [ ] 8.1 Worker 在完成 a2a_wait_mode=false 的 run 后（status ∈ {success, failed, cancelled}）：
  - 检查 caller_run_id != null
  - 构造 external_event 消息：
```
<external_event type="a2a_result">
  task_id: {run_id}
  agent_id: {own_assistant_id}
  status: success|failed|cancelled
  result: {output_json}    (success)
  error: {error_message}   (failed)
  session_id: {a2a_session_id}
</external_event>
```
  - 通过 add-async-mcp-callback 的 inject run 流程插入：
    - thread_id = caller 的 thread_id（由 caller_run_id 查 caller_thread_id）
    - 复用相同 INSERT 逻辑（priority=10, metadata.source='a2a_callback'）

- [ ] 8.2 不复用 callback HTTP 端点（不需要外部 callback URL）
- [ ] 8.3 Worker 在 cmd/worker 主路径加 a2a_callback 函数（与现有 mcp_callback 区分）

## 9. session 清理

- [ ] 9.1 Phase 10 cronjob 定义清理逻辑，本 proposal 仅约定 SQL：
```sql
SELECT DISTINCT thread_id FROM runs
WHERE metadata_json->>'a2a_task' = 'true'
  AND thread_id LIKE 'a2a-session-%'
  AND updated_at < NOW() - INTERVAL '30 days'
```

## 10. A2A 工具与 Subagent 工具共存

- [ ] 10.1 Worker 加载 Agent 工具列表时：
  - subagent_enabled=true → 注入 `task` 工具（不本 proposal 范围）
  - 始终注入 `a2a_call` + `discover_agents`
- [ ] 10.2 即使 Agent.tool_groups = [] 也仍注入 A2A 工具（A2A 不属于 Tool Group）
- [ ] 10.3 SOUL 默认追加提示（不本 proposal 范围，由 SOUL 模板系统处理）

## 11. 指标

- [ ] 11.1 `a2a_tasks_total{caller_agent, target_agent, wait_mode, status}` (Counter)
- [ ] 11.2 `a2a_task_duration_seconds{target_agent}` (Histogram)
- [ ] 11.3 `a2a_call_latency_seconds{wait_mode}` (Histogram)
- [ ] 11.4 `a2a_discover_calls_total{caller_agent}` (Counter)
- [ ] 11.5 `a2a_session_active` (Gauge)

## 12. 错误码

- [ ] 12.1 错误码：
  - `agent_not_visible` (403)
  - `a2a_target_disabled` (403) — 同 agent_disabled，区分链路
  - `a2a_target_not_found` (404)
  - `a2a_session_not_found` (404)
  - `a2a_timeout` (504)
  - `service_token_invalid` (401)
  - `service_token_expired` (401)

## 13. 测试

- [ ] 13.1 `card_test.go`：完整 BuildAgentCard 字段
- [ ] 13.2 `discover_test.go`：可见性过滤 SQL + skill 匹配
- [ ] 13.3 `a2a_call_test.go`：mock service token + mock /tasks/send + 同步等待 + 异步立返
- [ ] 13.4 `service_token_test.go`：sign / verify / 过期

## 14. 集成测试

- [ ] 14.1 完整 A2A 链路：
  - 创建 Agent A + Agent B（同 Team）
  - publish A + B → agent_card 写入
  - A 内部调 discover → 返回 B 信息
  - A 调 a2a_call(B, wait=true) → B 收到 + 回复 → A 收到
  - A 调 a2a_call(B, wait=false) → A 立即返回 task_id → B 完成后 A 收到 external_event
- [ ] 14.2 跨 Team 可见性：
  - Team T1 的 private B → T2 的 A 调用 403
  - 改 B.visibility=public → T2 的 A 调用通过

## 15. 文档

- [ ] 15.1 docs/a2a-guide.md：A2A 调用模式 + 同步/异步选择 + session 复用
- [ ] 15.2 docs/api/a2a.md：端点 spec
