# Implementation Tasks: add-team-usage-aggregation

## 1. store 聚合方法

- [ ] 1.1 定义 `GetTeamUsage(ctx, teamID, windowDays)` 接口（QuotaStore 或新建 TeamUsageStore 接口，避免 worker↔ratelimit 循环）
- [ ] 1.2 实现 runs 聚合 SQL：先查 team 下 agent_id 列表，再 `SELECT agent_id, COUNT(*), SUM(total_tokens) ... GROUP BY agent_id`（窗口过滤 created_at）
- [ ] 1.3 实现趋势 SQL：`date_trunc('day', created_at)` 按天聚合最近 30 天
- [ ] 1.4 实现 quota_limit 批量查：`agent_quotas WHERE agent_id IN (...)`
- [ ] 1.5 实现 rpm_current 批量读：Redis MGET 按 agent key
- [ ] 1.6 空 team 返回空结构（agent_id 列表空时短路返回）

## 2. handler 与路由

- [ ] 2.1 新增 usage handler（team handler 注入 TeamUsageStore，或独立 internal/team/handler/usage.go）
- [ ] 2.2 `GET /api/teams/{tid}/usage` 挂 JWT + `RequireTeamRole("member")`（member 以上可看）
- [ ] 2.3 组装响应：total_calls/total_tokens/window_days/agents（含 name，JOIN agents）/trend
- [ ] 2.4 权限不足 403 `team_role_denied`，空 team 200 空结构
- [ ] 2.5 集成测试：成功聚合 / 空 team 空结构 / 权限不足 403 / 聚合数值正确（testcontainers pg + Redis）

## 3. 验证

- [ ] 3.1 `go build ./...` 通过
- [ ] 3.2 `go test ./internal/team/... ./internal/ratelimit/...` 通过
- [ ] 3.3 `golangci-lint run` 改动包 0 issue
- [ ] 3.4 `openspec validate add-team-usage-aggregation --strict` 通过
