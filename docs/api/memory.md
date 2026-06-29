# Memory Management API

Agent Admin 查看 / 清空 / 手工触发用户记忆。路由挂在 **admin** JWT 组（`/api/agents/:name/memories`），由 `rbac.RequireAgentRole` 守卫。

`:name` 是 Agent 名（team 内唯一），handler 通过 `rbacStore.ResolveAgent` 解析为 `agent_id`（同 sandbox/join 模式）。

## 查看用户记忆

```
GET /api/agents/{name}/memories?uid={uid}
```

- **鉴权**：`RequireAgentRole(admin, write, read)`
- **返回**：该 `(uid, agent_id)` 下所有记忆，按 `updated_at` 倒序。**不含 `embedding` 字段**（节省带宽 + 安全）。

```json
{
  "uid": "u1",
  "agent_id": "agent-rewriter",
  "items": [
    {
      "id": 7,
      "memory_type": "fact",
      "fact_category": "preference",
      "content": "用户偏好正式语气",
      "confidence": 0.9,
      "source_thread_id": "thread-abc",
      "updated_at": "2026-06-30T10:00:00Z"
    },
    {
      "id": 1,
      "memory_type": "top_of_mind",
      "content": "用户本周忙于季度汇报",
      "confidence": 1.0,
      "updated_at": "2026-06-30T09:00:00Z"
    }
  ]
}
```

错误码：

| 状态 | code | 说明 |
|------|------|------|
| 400 | `missing_uid` | 缺 `uid` 查询参数 |
| 400 | `agent_name_ambiguous` | name 跨 team 歧义 |
| 404 | `agent_not_found` | Agent 不存在或已软删 |

## 清空用户记忆

```
DELETE /api/agents/{name}/memories?uid={uid}
```

- **鉴权**：`RequireAgentRole(admin)`
- **行为**：`DELETE FROM agent_memories WHERE uid=? AND agent_id=?`，写审计 WARN 日志（`memories_deleted` + agent_id + uid + rows + operator_user_id）。
- **返回**：`204 No Content`。

> v0.1 不强清 Redis `mem_snapshot:*`（TTL 1h 自然失效）。

## 手工触发提取

```
POST /api/agents/{name}/memories/extract?uid={uid}
```

- **鉴权**：`RequireAgentRole(admin)`
- **行为**：`ZADD memory:queue {now} "{uid}:{agent_id}"`（score=now，立即到期），ExtractorLoop 下次 tick 即提取。
- **返回**：`202 Accepted`。

| 状态 | code | 说明 |
|------|------|------|
| 503 | `memory_disabled` | memory 队列未配置（`memory.enabled=false`） |

## 隔离边界

以下 run 不入队（不污染生产记忆）：

- **sandbox run**（`metadata.sandbox=true`）— Web 沙盒测试
- **eval run**（`thread_id` 前缀 `eval-`）— 评估场景
- **uid 缺失** — 外部调用方未传 uid

详见 `docs/memory-internals.md`。
