## Why

当前配额/用量端点（`GET /api/agents/:name/quota/usage`、`GET /api/agents/:name/runs`）全部按单个 agent 维度，没有 team 聚合端点。工作空间化菜单的"用量页"（`redesign-web-workspace-nav`）需要展示团队整体用量（总 token、各 agent 调用排名、趋势），必须有 team 维度聚合后端。这是用量页的后端依赖。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.2 用量页。

## What Changes

- 新增 `GET /api/teams/:tid/usage`（JWT，Team Member 以上即可——用量全员可看）：返回该 Team 下所有 agent 的用量聚合。
- 后端新增 team 维度聚合 store 方法 `GetTeamUsage(ctx, teamID)`：聚合 team 下 agents 的 runs（token/调用数/趋势）+ quota 实时数据（RPM/limit）。
- 聚合逻辑：先查 team 下所有 agent_id（agent_members/agents 表），再聚合 runs 表的 token/调用数按 agent 分组 + 时间序列；quota 实时数据逐 agent 读取或批量。
- 响应结构：总量卡片数据（总调用数、总 token、本期时间窗）+ 各 agent 调用排名 + 趋势时间序列点。

## Capabilities

### New Capabilities
<!-- 无 -->

### Modified Capabilities
- `team-rbac`: 新增 `GET /api/teams/{tid}/usage` 端点（Team Member 以上可看），属于 Team 管理端点家族。
- `rate-limit-quota`: 新增 team 维度用量聚合 store 方法（聚合 team 下 agents 的 runs + quota 数据），现有 store 接口仅支持单 agent 入参，需扩展。

## Impact

- **后端代码**：`internal/team/handler/`（新增 usage handler）或 `internal/ratelimit/handler/`（扩展）、store 层新增 `GetTeamUsage`（runs 聚合 SQL + quota 批量读取）、`AdminRunStore`/`QuotaStore` 接口扩展 team 入参。
- **API**：新增 `GET /api/teams/{tid}/usage`。
- **数据库**：无 schema 变更（复用 runs + agent_quotas + agents 表）。
- **前端**：本 change 不含前端；`redesign-web-workspace-nav` 的 TeamUsage.tsx 依赖本端点。
