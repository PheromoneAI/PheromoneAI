# Agent 生命周期

> 对应 OpenSpec change: `add-agent-crud-lifecycle`（Phase 5 第 1/3）
> 代码: `internal/agent/lifecycle.go`（状态机）、`internal/agent/handler/lifecycle.go`（端点）

Agent 的状态机控制一个 Agent 从草稿到归档的全过程。状态存于 `agents.status` 列（CHECK 约束 `draft/published/disabled/archived`，见 migration 0004）。

## 状态机图

```
                          publish (首次: 生成 AK/SK + Bearer)
        ┌──────────────────────────────────────────────────┐
        ▼                                                  │
     ┌────────┐  publish  ┌──────────┐  disable  ┌──────────┐
     │ draft  │──────────▶│ published │──────────▶│ disabled │
     └────────┘           └──────────┘           └──────────┘
        │                     │   ▲                  │   ▲
        │ archive             │   │ publish          │   │
        │                     ▼   │                  │   │
        │                  ┌──────────┐ archive       │   │
        │                  │ archived │◀──────────────┘   │
        │                  └──────────┘                   │
        │ archive             │                           │
        └────────────────────▶│                           │
                             │                            │
                             │ restore (置 draft, 不重置凭证)│
                             ▼                            │
                          ┌────────┐  publish  ┌──────────┐│
                          │ draft  │──────────▶│ published ││
                          └────────┘           └──────────┘│
                                                       ▲   │
                                                       └───┘
                                  (disabled → published 经 publish)
```

简化表达（合法转移）：

| from | action | to |
|------|--------|----|
| draft | publish | published |
| published | disable | disabled |
| disabled | publish | published |
| draft | archive | archived |
| published | archive | archived |
| disabled | archive | archived |
| archived | restore | draft |

## 转移规则

- **archived 不能直接 publish**：必须先 `restore` 回 `draft`，再 `publish`。强制走 draft 阶段让用户决定是否重新发布。
- **draft 不能 disable**：draft 从未发布，没有"停用"语义。
- **restore 仅 archived**：非 archived 状态调用 restore 返回 `409 invalid_status_transition`。
- **任何状态可 archive**：draft/published/disabled 都能直接归档。
- **软删除独立于状态机**：`DELETE /api/agents/:name` 置 `deleted_at = NOW()`，与 status 无关。软删除后的 restore **v0.1 不暴露**（由 cronjob 之外的 admin 端点处理，未来扩展）。

非法转移统一返回 `409 invalid_status_transition`，body 含 `current_status` 与 `requested_action`：

```json
{
  "error": "invalid_status_transition",
  "message": "this status transition is not allowed",
  "details": { "current_status": "archived", "requested_action": "publish" }
}
```

## 端点

| 端点 | 守卫 | 合法当前状态 |
|------|------|------------|
| `POST /api/agents/:name/publish` | RequireAgentRole(admin, write) | draft, disabled |
| `POST /api/agents/:name/disable` | RequireAgentRole(admin, write) | published |
| `POST /api/agents/:name/archive` | RequireAgentRole(admin) | draft, published, disabled |
| `POST /api/agents/:name/restore` | RequireAgentRole(admin) | archived |

## publish 前置校验

publish 除状态机外还校验：

1. **soul 非空**：空字符串或 NULL → `422 soul_required`（不修改 status）。
2. **model 可用**：当 `agents.model_name` 指向某 `team_models.id` 时，该行必须 `enabled=TRUE`；不存在或被禁用 → `422 model_not_available`。`model_name` 为 NULL 时允许（运行时由 Worker `LoadModel` 回退 `company_config.default_model`）。

## 首次发布与凭证

首次发布（agent 尚无凭证）触发 `credentials.OnFirstPublish` hook 生成 AK/SK + 默认 Bearer Token，响应体带 `secret_key` + `default_bearer_token` + `display_once: true`（仅此一次回显明文）。

> **v0.1 注**：`add-agent-crud-lifecycle` 落地时 `add-agent-credentials` 尚未实现，hook 为 `NoopCredentialsHook`（不生成凭证，响应不含 secret 字段）。`add-agent-credentials` 接管后替换 hook 实现即可，publish 流程不变。

## status 变更不触发能力缓存失效

publish/disable/archive/restore 只改 status，不改能力配置（skills/mcp/tool_groups），因此**不调用** `loader.Invalidate`。disable/archive 通过 status 检查阻止外部 API 调用（`/api/v1/*` 在 `add-agent-external-api` 中校验 status=published）。

## 软删除

`DELETE /api/agents/:name` 置 `deleted_at = NOW()`：

- 立即从所有列表/详情接口消失（`WHERE deleted_at IS NULL`）。
- 释放 `(team_id, name)` 部分唯一索引槽位，同 name 可立即重建。
- 外部 API 返回 `404 agent_not_found`。
- `deleted_at < NOW() - INTERVAL '30 days'` 的行由 Phase 10 cronjob 物理删除。
