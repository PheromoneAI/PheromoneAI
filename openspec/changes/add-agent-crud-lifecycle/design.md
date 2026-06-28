# Design Decisions

## 状态机表达

| 转移 | 触发端点 | 副作用 |
|------|---------|--------|
| draft → published | `publish` | 首次：生成 AK/SK + 默认 Bearer Token |
| published → disabled | `disable` | 外部 API 403；A2A 不可见；进行中 run 不打断 |
| disabled → published | `publish` | 重新放行 |
| draft → archived | `archive` | 不可运行 |
| published → archived | `archive` | 同上 + A2A 不可见 |
| disabled → archived | `archive` | 同上 |
| archived → draft | `restore` | 不重置凭证（已存在的 AK/SK 保留） |
| 任何 → 软删除 | `DELETE` | deleted_at = NOW() |

实现：`CanTransition(from, action) (to, error)` 返回目标状态或错误。错误信息明确 `cannot publish from archived`。

不实现：

- `unarchive → published` 直跳（强制走 draft 阶段，让用户决定要不要重新发布）
- 软删除后的 `restore`（由 cronjob 之外的 admin 端点处理，v0.1 不暴露）

## 创建 Agent 的事务

`POST /api/teams/{tid}/agents` 事务边界：

```sql
BEGIN;
INSERT INTO agents (agent_id, ...) VALUES ($1, ...);
INSERT INTO agent_members (agent_id, user_id, role) VALUES ($1, $current_user, 'admin');
COMMIT;
```

任一失败回滚。`agent_members` 自动 admin 行让创建者立即对该 Agent 拥有完整权限，符合 `team-rbac` spec。

不在事务内做：拉模型校验 / 拉 skills 校验（删除字段，PATCH 时再做）。

## name 唯一性约束依赖 DB 索引

`add-schema-agents` 已建：`UNIQUE (team_id, name) WHERE deleted_at IS NULL`。

handler 不预先 SELECT 检查（避免竞态），直接 INSERT 让 PG 抛 unique violation，捕获后映射为 409 `agent_name_taken`。

## PATCH 字段白名单

PATCH 仅允许业务字段，禁止 `agent_id` / `team_id` / `status` / `created_by` / `deleted_at`。状态修改强制走专门端点，避免误操作。

## visibility 改动的特殊权限

spec 矩阵明确：visibility 改动 Agent Admin 或 Team Owner 才可。但 PATCH 通用中间件是 `RequireAgentRole("admin","write")`（允许 write）。

解决方式：handler 内部二次校验——读取请求字段，若包含 visibility 且调用者非 Admin/Team Owner，返回 403 `agent_role_denied_visibility`。

不通过路由层拆两个端点的原因：避免前端表单提交时根据字段动态切换 URL。

## 复制不带凭证 / 记忆 / 历史

复制场景：用户基于已有 Agent 实验改良。带历史会导致：

- 沙盒污染（继承的 thread）
- 凭证误用（旧 AK/SK 仍是旧 Agent 的）
- 用户混乱

明确不复制清单：
- runs / run_events
- agent_memories
- agent_api_tokens
- agents.access_key / secret_key_encrypted（新 publish 时新生成）
- agent_channels（暂未实现）
- agent_members（仅当前用户作为 admin，不复制原 Agent 其他成员）

## 导入导出 schema_version

`schema_version=v0.1` 字段是为日后版本兼容预留。当前仅校验等于 `v0.1`，未来 v0.2 schema 升级时：

- 新版本可识别旧版本字段，缺失字段使用默认值
- 旧版本不识别新版本，导入时报 400 `invalid_export_schema`

不实现版本转换工具（v0.2 再加）。

## 导入校验的关联引用

导出使用 `name + version` 而非 ID，原因：

- ID 全局唯一但跨环境（dev / staging / prod）不可复用
- name 跨环境稳定（Skill 名同步策略）

导入时 query：`SELECT skill_id FROM skills_registry WHERE name=? AND enabled=TRUE`。

未匹配的 skill / mcp / model 返回 422 + 详细列表，前端可让用户先在目标 Team 注册再导入。

## 跨 Team 公开 Agent 视图

`GET /api/agents/public` 不要求 RBAC（只看公开 Agent），但要求 JWT 鉴权（避免被爬）。

支持 `?team_id=` 筛选某 Team 下的 public Agent，用于 A2A 选择目标 Agent 时的"按 Team 浏览"。

## 列表 q 关键词搜索实现

```sql
WHERE LOWER(name) LIKE LOWER($q) OR LOWER(description) LIKE LOWER($q)
```

不引入全文搜索（PG `tsvector`）：v0.1 Agent 数量预期 < 1000 / Team，LIKE 已够；引入 tsvector 需 GIN 索引和 trigger 维护。

## 列表查询的 COUNT 优化

分页响应需要 `total`。两种方式：

| 方案 | 取舍 |
|------|------|
| `SELECT COUNT(*) OVER()` 在 list 中带 | 一次查询，性能 OK，但加 ROW_NUMBER 复杂 |
| 单独跑 `COUNT(*)` | 简单，两次查询 |

**采纳**：单独跑。Agent 总量小，COUNT 极快。代码也更易读。

## hook 调用顺序

publish 时副作用：

```go
// pseudo
tx.UpdateAgentStatus(agentID, "published")
if firstPublish {
    sk, bearer := credentials.OnFirstPublish(ctx, tx, agentID) // 在事务内生成 AK/SK / Bearer Token
}
tx.Commit()
resp := AgentResponse{...}
if firstPublish {
    resp.SecretKey = sk
    resp.DefaultBearerToken = bearer
    resp.DisplayOnce = true
}
```

`credentials.OnFirstPublish` 由 `add-agent-credentials` proposal 实现，本 proposal 通过 hook 接口约定，编译期通过空实现避免循环依赖。

## 与 add-plugin-registry 的接驳

PATCH 中改 `tool_groups` 字段后必须调 `loader.Invalidate(agent_id)`：

```go
if reqHasField("tool_groups") {
    loader.Invalidate(agentID)
}
```

`skills` / `mcp_servers` 字段在本 proposal 不可改（必须走 `PUT /api/agents/{name}/skills` 等专门端点，已由 `add-plugin-registry` 实现）。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| go-playground/validator | DTO 字段多但校验简单，手写更可控 |
| jsonschema 库 | import 校验靠业务逻辑，不上 schema 库 |
| copy 库 (jinzhu/copier) | 复制路径手写更清楚 |
