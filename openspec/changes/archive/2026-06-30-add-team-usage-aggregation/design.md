## Context

现有用量数据源：`runs` 表（含 input/output/total_tokens、status、created_at、agent_id）、`agent_quotas` 表（4 维度 limit 配置）、Redis 计数器（实时 RPM/token 用量）。但所有读取端点（`GET /api/agents/:name/quota/usage`、`GET /api/agents/:name/runs`）和 store 方法（`QuotaHistory(ctx, agentID)`、`AdminRunStore.ListRuns(ctx, RunListFilter.AgentID)`）都只接受单个 agent，无 team 维度聚合。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.2 用量页。

## Goals / Non-Goals

**Goals:**
- `GET /api/teams/{tid}/usage` 返回 team 维度用量聚合。
- 聚合 runs 的 token/调用数（按 agent 分组 + 时间序列趋势）。
- 聚合 quota 实时数据（各 agent RPM/limit）。
- 用量全员可看（Team Member 以上）。

**Non-Goals:**
- 实时推送（轮询即可）。
- 自定义时间窗（本期固定窗口，如最近 30 天）。
- 前端图表（`redesign-web-workspace-nav`）。
- 跨 team 聚合（平台 Admin 跨 team 视图后续）。

## Decisions

### 决策 1：聚合在 SQL 层而非前端 N+1

- 后端一条聚合 SQL：`SELECT agent_id, COUNT(*), SUM(total_tokens), ... FROM runs WHERE agent_id IN (team 下 agents) AND created_at >= 窗口起 GROUP BY agent_id`。
- **理由**：前端遍历 team 下 agents 逐个拉 runs 是 N+1，分页 total 截断还不准。SQL 聚合准确高效。
- team 下 agent_id 列表：查 `agents WHERE team_id = $1 AND deleted_at IS NULL`。

### 决策 2：趋势时间序列用 SQL `date_trunc` 聚合

- `SELECT date_trunc('day', created_at), SUM(total_tokens), COUNT(*) ... GROUP BY 1`，按天聚合最近 30 天。
- 避免拉全量 runs 到 Go 层再算。

### 决策 3：quota 实时数据批量读取

- Redis 计数器是按 agent key 的，team 聚合需遍历 team 下 agents 逐个读 Redis 计数（Redis 单 agent key 读取很快，N 个 agent 的 N 次 Redis GET 可接受，或用 MGET 批量）。
- limit 配置从 `agent_quotas` 表批量查 `WHERE agent_id IN (...)`。

### 决策 4：用量全员可看（Team Member 以上）

- 不限 owner/admin。用量是 team 内透明信息，成员也应看到（用户决策）。
- RBAC：`RequireTeamRole("member")` 即可（member 以上含 admin/owner）。

### 决策 5：端点归属 team-rbac，数据源跨 rate-limit-quota

- 端点 `GET /api/teams/{tid}/usage` 属 team 端点家族，spec delta 落 team-rbac。
- store 聚合方法（runs + quota）涉及 rate-limit-quota 的 QuotaStore，spec delta 落 rate-limit-quota。
- handler 实现可在 team handler 注入 QuotaStore + RunStore，或独立 usage handler。

### 决策 6：空 team 返回空结构非 404

- team 无 agents 时返回 `{ total_calls: 0, total_tokens: 0, agents: [], trend: [] }`，非 404。

## Risks / Trade-offs

- [大 team 聚合慢] → 聚合 SQL 加 created_at 索引（runs 已有）；窗口限 30 天；后续可加物化视图/缓存。
- [Redis 计数 N 次 GET] → MGET 批量；team agent 数通常不大。
- [quota 数据源分散] → 文档明确 runs 走 PG、实时 RPM 走 Redis、limit 走 agent_quotas，handler 组装。

## Migration Plan

无 schema 变更。部署：上线 store 方法 + handler + 路由。回滚删路由。

## Open Questions

无。
