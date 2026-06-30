## Context

侧栏由 `web/config/routes.ts` 静态驱动（团队 + 平台管理两项），非管理员只剩一项。`TeamDetail.tsx` 用 antd Tabs（非路由 Tab）组织 Agent/成员/模型/设置。`TeamMembers`/`TeamModels` 已支持 `embedded` prop（双模式）。`app.tsx` layout 未用 `menu.request`（pro-components 3.1.12 支持）。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.2。

## Goals / Non-Goals

**Goals:**
- 工作空间切换器 + Team 内 6 项导航，非管理员也不空。
- 6 个 Team 子页独立路由。
- 概览页有内容（统计 + 最近活动）。
- 用量页（依赖后端聚合）。
- TeamDetail Tabs 废弃。

**Non-Goals:**
- Agent 详情页路由（保持不变）。
- 平台管理员视图（保持不变，仅侧栏入口）。
- 后端用量聚合（`add-team-usage-aggregation`）。

## Decisions

### 决策 1：menu.request 动态菜单而非手写 Sider

- `app.tsx` layout 返回 `menu.request` 异步拉 `GET /api/teams`。
- **理由**：复用 ProLayout 菜单能力（选中态、折叠、图标），改动小。手写 Sider 绕开 ProLayout 改动大。
- 菜单结构：顶部"工作空间"分组（当前 Team 名 + 切换下拉）+ 当前 tid 的 6 项子导航。当前 tid 从 `location.pathname` 解析。

### 决策 2：Team 内导航 6 项对应 6 个一级路由

- overview/agents/models/members/usage/settings 各自独立路由页，侧栏导航直接对应路由。
- **理由**：用户决策 A（全工作空间化，路由重构）。独立路由利于深链、书签、权限细分。

### 决策 3：TeamDetail Tabs 废弃，拆独立页

- TeamDetail.tsx 删除，agent Tab 内联 JSX 拆成 TeamAgents.tsx（AgentCard 网格 + 新建按钮）。
- TeamMembers/TeamModels 改 `embedded=false` 作独立页（已支持）。
- TeamSettings 加独立路由。
- `/teams/:tid` redirect → `/teams/:tid/overview`。

### 决策 4：概览页内容

- 统计卡片（Agents 数 / 成员数 / 模型数 / 本月调用，来自现有 `GET /api/teams/:tid/agents`/members/models + usage 端点）。
- 最近活动（最近 N 条 runs，按 team 聚合，复用 usage 数据或 runs 端点）。
- 快捷操作（新建 Agent / 邀请成员）。

### 决策 5：用量页全员可看

- 路由 access 不挂 owner/admin 限制，Team Member 以上即可（与后端 `add-team-usage-aggregation` 一致）。

### 决策 6：登录后 redirect 到首个 Team 概览

- `/teams` 列表页保留作"全部团队"入口（工作空间切换器的"全部团队"进）。
- 登录回调（AuthCallback）有 team 时跳 `/teams` → 自动 redirect 首个 Team 概览。0 团队跳 `/onboarding`。

## Risks / Trade-offs

- [menu.request 与路由表菜单冲突] → 路由表 Team 相关项 `hideInMenu:true`，菜单完全由 menu.request 生成，避免双重。
- [概览页/用量页后端数据未就绪] → overview 统计复用现有端点；usage 依赖 `add-team-usage-aggregation`，apply 顺序保证后端先。
- [TeamDetail 废弃影响深链] → 旧 `/teams/:tid` redirect 到 overview，兼容。

## Migration Plan

无后端。部署：前端构建。回滚还原 routes.ts + TeamDetail。

## Open Questions

无。
