# Spec Delta: team-rbac

## MODIFIED Requirements

### Requirement: Agent 列表壳端点

系统 SHALL 在 Team 详情下提供 Agent 列表端点路由占位；当 `add-agent-crud-lifecycle` 部署后，占位逻辑由真实查询替换，URL / 中间件 / 错误码契约保持不变。

#### Scenario: 替换为真实查询

- **WHEN** `add-agent-crud-lifecycle` 部署后 Team Member GET `/api/teams/{tid}/agents`
- **THEN** Gateway 走真实查询：JOIN agents WHERE team_id=? AND deleted_at IS NULL
- **AND** 支持 `?status=`、`?q=`、`?page=`、`?page_size=`
- **AND** 排序 updated_at DESC
- **AND** body 结构仍为 `{items, page, page_size, total}`，items 内字段升级为完整 AgentResponse

#### Scenario: 非成员访问拒绝

- **WHEN** 非 Team 成员访问 `/api/teams/{tid}/agents`
- **THEN** 返回 403 `team_role_denied`
