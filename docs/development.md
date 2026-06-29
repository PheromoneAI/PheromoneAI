# 沙盒调试指南

Web 沙盒用于在发布前测试 Agent。沙盒 run 与生产 run 严格隔离：独立的 `sandbox-` 前缀 thread_id、`metadata.sandbox=true` 标记、Worker 跳过 published 状态校验。

## 沙盒与生产的隔离

| 维度 | 生产（外部 API） | 沙盒 |
|------|------------------|------|
| 端点 | `POST /api/v1/agents/:id/runs/stream`（gateway） | `POST /api/agents/:name/sandbox/runs/stream`（admin） |
| 鉴权 | Bearer / HMAC | JWT + `RequireAgentRole(admin,write)` |
| Agent 状态 | 必须 `published` | `draft` / `disabled` 均可（软删仍 404） |
| thread_id | 任意 / 自动 `external-...` | 强制 `sandbox-` 前缀，否则 400 `sandbox_thread_id_invalid` |
| source | `api` | `sandbox` |
| metadata | `source/client_ip/client_ua/auth_method` | 额外 `sandbox:true` + `operator_user_id` |
| 配额 | 计入（Phase 8） | 跳过（Worker 检测 `metadata.sandbox=true` 跳过 published + 配额） |

`metadata.sandbox=true` 是 Worker 的旁路开关：`internal/worker/runner.go` 检测它后跳过 `published` 校验，让 draft Agent 也能执行。`source=sandbox` 让 SQL / Loki 查询自然分桶。

## 调试流程

### 1. 创建 draft Agent

```bash
curl -X POST http://localhost:8080/api/teams/team-1/agents \
  -H "Authorization: Bearer <jwt>" \
  -d '{"name":"mybot","soul":"be helpful"}'
```

Agent 默认是 `draft`，无需发布即可在沙盒测试。

### 2. 发起沙盒对话

```bash
curl -N -X POST http://localhost:8080/api/agents/mybot/sandbox/runs/stream \
  -H "Authorization: Bearer <jwt>" \
  -H "Content-Type: application/json" \
  -d '{"input":[{"role":"user","content":"你好"}]}'
```

预期输出（逐帧）：

```
event: pending
data: {"run_id":"run-xxx"}

event: token
data: {"delta":"你"}

event: token
data: {"delta":"好"}

event: end
data: {"status":"success","output":...,"total_tokens":42}
```

### 3. 指定 thread_id（多轮）

```bash
curl -N -X POST .../api/agents/mybot/sandbox/runs/stream \
  -H "Authorization: Bearer <jwt>" \
  -d '{"thread_id":"sandbox-debug-1","input":[...]}'
```

- 不带 `sandbox-` 前缀 → 400 `sandbox_thread_id_invalid`。
- 不传 → 自动生成 `sandbox-{agent_id}-{user_id}-{rand}`，每次新建不复用。

### 4. 断线重连

刷新页面或网络中断后，用 join 端点恢复：

```bash
curl -N http://localhost:8080/api/threads/sandbox-debug-1/runs/run-xxx/join \
  -H "Authorization: Bearer <jwt>" \
  -H "Last-Event-ID: 0-5"
```

- `Last-Event-ID` 续传：仅推 entry_id > 该值的事件。
- run 已结束且 Stream 在 TTL 内（1h）→ 立即重放历史 + end 帧。
- Stream 已过期 → 410 `event_log_expired`，回退 REST 取最终结果。

## 常见问题

### 沙盒请求返回 403 `agent_role_denied`

用户对该 Agent 没有 `admin` 或 `write` 角色。让 Team Owner 把用户加为 Agent 成员（`POST /api/agents/:name/members`）。

### 沙盒请求返回 404 `agent_not_found`

Agent 已被软删除。沙盒不允许访问已删 Agent——先 restore 或新建。

### SSE 连接立即返回 410 `event_log_expired`

携带了 `Last-Event-ID` 但该 run 的 Stream 已过 1h TTL。去掉 `Last-Event-ID` 重新订阅（首次订阅从 `0-0` 起读），或用 REST 拉最终结果。

### 沙盒能跑但发布后外部 API 403 `agent_disabled`

外部 API 要求 `published` 状态。沙盒不要求，但生产端点要求。先 `POST /api/agents/:name/publish`。

## 架构参考

事件流：Web → admin（沙盒/join）→ Redis Stream ← Worker（eino 执行）→ SSE → Web。详见 `docs/architecture.md` 与 `openspec/ARCHITECTURE.md`。SSE 帧格式见 `docs/sse.md`。
