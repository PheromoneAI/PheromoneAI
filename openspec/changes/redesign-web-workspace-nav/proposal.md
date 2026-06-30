## Why

左侧菜单当前是静态两项（团队 / 平台管理），非平台管理员只剩"团队"一项，侧栏大片留白，首屏也只是列表，整体很空。需改为"工作空间切换器 + Team 内导航"模式，任何角色进来都有完整导航与首屏内容。这是工作空间化菜单 + 路由重构。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.2。

## What Changes

- 侧栏改为：顶部"工作空间切换器"（Team 下拉，切换跳 `/teams/:tid/overview`）+ 当前 Team 内 6 项导航。
- 用 ProLayout `menu.request` 异步拉 `GET /api/teams` 生成菜单 + `location` 推算当前 tid 生成子项。
- 路由重构：`/teams/:tid` 下新增 6 个一级路由子页：
  - `/teams/:tid/overview`（新建：统计卡片 + 最近活动 + 快捷操作）
  - `/teams/:tid/agents`（新建：从 TeamDetail agent Tab 拆出）
  - `/teams/:tid/models`（改造：独立路由页，TeamModels embedded=false）
  - `/teams/:tid/members`（改造：独立路由页，TeamMembers embedded=false）
  - `/teams/:tid/usage`（新建：用量全员可看，依赖 `add-team-usage-aggregation`）
  - `/teams/:tid/settings`（改造：加独立路由）
- `/teams/:tid` redirect → `/teams/:tid/overview`。
- `TeamDetail.tsx`（antd Tabs 容器）废弃，Tab 逻辑拆进各独立页。
- `/teams` 列表页保留作"全部团队"入口；登录后 redirect 到首个 Team 概览。
- 0 团队引导 `/onboarding`。平台管理员侧栏底部多"平台管理"项（保持 access:canPlatformAdmin）。

## Capabilities

### New Capabilities
<!-- 无 -->

### Modified Capabilities
- `web-frontend`: 路由结构重构（6 个 Team 子页）、Team 详情 Tab 废弃改独立路由、新增工作空间导航（menu.request 动态菜单 + Team 切换器）。

## Impact

- **前端代码**：`web/config/routes.ts`（重构）、`web/src/app.tsx`（layout 加 menu.request）、`web/src/pages/Teams/`（新建 TeamOverview/TeamAgents/TeamUsage，改造 TeamModels/TeamMembers/TeamSettings 独立路由，废弃 TeamDetail）。
- **依赖**：`add-team-usage-aggregation` 的 `GET /api/teams/:tid/usage` 端点（TeamUsage 页）。
- **后端**：无。
