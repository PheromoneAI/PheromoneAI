# Implementation Tasks: redesign-web-workspace-nav

## 1. 路由重构

- [ ] 1.1 `web/config/routes.ts`：新增 `/teams/:tid/overview`、`/teams/:tid/agents`、`/teams/:tid/usage`、`/teams/:tid/settings` 路由
- [ ] 1.2 `/teams/:tid/members`、`/teams/:tid/models` 改独立路由页（embedded=false）
- [ ] 1.3 `/teams/:tid` redirect → `/teams/:tid/overview`
- [ ] 1.4 Team 相关路由表项 hideInMenu:true（菜单交 menu.request）
- [ ] 1.5 `/teams` 列表页保留；登录后/访问 /teams 时 redirect 首个 Team 概览

## 2. 工作空间菜单

- [ ] 2.1 `web/src/app.tsx` layout 加 `menu.request`，异步拉 `GET /api/teams`
- [ ] 2.2 生成"工作空间切换器"（当前 Team 名 + 切换下拉，切换跳 /teams/:tid/overview）
- [ ] 2.3 从 location.pathname 解析当前 tid，生成 6 项子导航（概览/Agents/模型/成员/用量/设置）
- [ ] 2.4 平台管理员侧栏底部加"平台管理"项（access:canPlatformAdmin）
- [ ] 2.5 0 团队引导 /onboarding

## 3. Team 子页

- [ ] 3.1 新建 `Teams/TeamOverview.tsx`：统计卡片（Agents/成员/模型/本月调用）+ 最近活动 + 快捷操作
- [ ] 3.2 新建 `Teams/TeamAgents.tsx`：从 TeamDetail agent Tab 拆出（AgentCard 网格 + 新建按钮）
- [ ] 3.3 改造 `Teams/TeamModels.tsx` 独立路由页（embedded=false）
- [ ] 3.4 改造 `Teams/TeamMembers.tsx` 独立路由页（embedded=false）
- [ ] 3.5 改造 `Teams/TeamSettings.tsx` 加独立路由
- [ ] 3.6 新建 `Teams/TeamUsage.tsx`：总量卡片 + Agent 调用排名 + 趋势图（@ant-design/charts），调 GET /api/teams/:tid/usage
- [ ] 3.7 废弃 `Teams/TeamDetail.tsx`（antd Tabs 容器），删除或保留 redirect 兼容

## 4. 验证

- [ ] 4.1 `npm run typecheck` 0 error
- [ ] 4.2 `npm run lint` 改动文件 0 error
- [ ] 4.3 `npm run build` 通过
- [ ] 4.4 手动验证：非管理员侧栏导航完整不空 / 工作空间切换 / 各子页路由 / 概览页有内容 / 用量页（依赖 add-team-usage-aggregation）/ 0 团队引导
- [ ] 4.5 `openspec validate redesign-web-workspace-nav --strict` 通过
