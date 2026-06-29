# Change: Web 登录页 + onboarding + Team 管理页面

## Why

`web-frontend` spec 已定义完整前端规范（Ant Design Pro V6 + Umi 4 + React 19）。`bootstrap-web-skeleton` 已搭好骨架（含 Pro Layout + Auth model + 主题）。本 proposal 实现第一批可用页面：

1. 登录 / OIDC 回调
2. Onboarding 引导
3. Team 列表（ProList 卡片）
4. Team 详情（含 Agent 列表占位 + 成员管理 + 模型管理）
5. 平台 Admin 跨 Team 视图

这是用户登录后能看到的第一批界面，覆盖 Phase 4 后端能力。

## What Changes

- 新增页面：
  - `src/pages/Login.tsx` — GitHub OIDC 入口
  - `src/pages/AuthCallback.tsx` — OIDC 回调处理
  - `src/pages/Onboarding.tsx` — 引导
  - `src/pages/teams/TeamList.tsx` — Team 列表（ProList 卡片）
  - `src/pages/teams/TeamDetail.tsx` — Team 详情 / Agent 列表
  - `src/pages/teams/TeamMembers.tsx` — 成员管理 (ProTable)
  - `src/pages/teams/TeamModels.tsx` — 模型管理 (ProTable)
  - `src/pages/admin/AdminTeams.tsx` — 平台 Admin 跨 Team
- 新增组件：
  - `src/components/team/TeamCard.tsx`
  - `src/components/team/CreateTeamModal.tsx` (ModalForm)
  - `src/components/team/AddMemberModal.tsx`
  - `src/components/team/AddModelForm.tsx` (DrawerForm，含 API Key 输入)
  - `src/components/agent/AgentCard.tsx`（带状态徽章 + 可见性 + 调用统计占位）
- 新增 hooks：
  - `src/services/api/team.ts` — useTeamList / useTeamDetail / useCreateTeam / useUpdateTeam
  - `src/services/api/teamMember.ts`
  - `src/services/api/teamModel.ts`
  - `src/services/api/onboarding.ts`
- 新增路由配置（Umi 4 config/routes.ts）
- 新增 access 控制：`platform_admin` 与 `team_role` access 字段
- AntD theme token 应用（设计审美规范）

## Impact

- 影响 spec：`web-frontend` ADDED Requirements（路由配置细节、登录跳转流程、ProList 卡片样式、AntD theme token、access 控制）
- 影响代码：
  - 新建 `web/src/pages/{Login,AuthCallback,Onboarding}.tsx`
  - 新建 `web/src/pages/teams/*`
  - 新建 `web/src/pages/admin/AdminTeams.tsx`
  - 新建 `web/src/components/{team,agent}/*`
  - 新建 `web/src/services/api/{team,teamMember,teamModel,onboarding}.ts`
  - 修改 `web/config/routes.ts`
  - 修改 `web/src/access.ts`
  - 修改 `web/src/app.tsx`（initialState 含 onboarding 检查）

## Dependencies

- `bootstrap-web-skeleton`（Pro V6 骨架 + Auth model + theme）
- `add-team-management`（后端 Team API）
- `add-model-management`（后端模型 API）
- `add-oidc-github-login`（OIDC 端点）

## Non-goals

- 不实现 Agent 详情页（`add-web-agent-detail-tabs`）
- 不实现评估面板（`add-web-eval-panel`）
- 不实现 Skill / MCP 管理 UI（`add-web-agent-detail-tabs` 顺带处理或后续 proposal）
- 不实现 Team Avatar 上传（v0.2，目前外链 URL 输入框）
- 不实现深色模式（spec 已明确浅色默认）
- 不实现移动端完整适配（< 768px 仅基础可用）
- 不实现 i18n 多语言（v0.2，默认中文）
