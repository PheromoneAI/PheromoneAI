## Why

创建/编辑表单一次铺满所有字段，新手被高级选项吓退。头像字段是纯 URL 输入框，用户需自己托管图片。用户头像只能用 GitHub 头像无法更换。需统一"必填优先 + 高级折叠"风格，新增 AvatarUploader 组件 + 用户设置页（换头像 + 设用户名密码 + 改显示名）。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.3、§3.4、§3.5。

## What Changes

- 抽 `<AdvancedSection title>` 通用折叠容器组件，所有表单复用。
- **新建 Agent 向导**（`AgentNew.tsx`）：Step 3 模型与能力的高级项（thinking_enabled/reasoning_effort/subagent_enabled/max_concurrent_subagents/capabilities）进 Collapse 默认收起。
- **新建模型表单**（`AddModelForm.tsx`）：必填 4 字段 + api_base_url 主区，5 个调参 + enabled 进高级折叠。
- **新建 Team 表单**（`CreateTeamModal.tsx`）：团队名 + 显示名主区，描述 + 头像进高级折叠。
- **编辑表单**（ConfigTab、TeamSettings）：同样高级折叠默认收起（编辑也折叠，避免数据项太多）。
- **AvatarUploader 组件**：上传图片调 `POST /api/uploads`（依赖 `add-avatar-uploads`），返回 `/api/uploads/{key}` 存 avatar 字段。纯上传，不保留 URL 手填。
- 替换 Team/Agent 所有头像字段（CreateTeamModal/TeamSettings/AgentNew/ConfigTab）为 AvatarUploader。
- **用户设置页** `/settings`（hideInMenu）：换头像（PATCH /api/auth/me avatar）+ 设/改用户名密码（PATCH /api/auth/me username+password，依赖 `add-password-auth`）+ 改显示名。顶栏头像 dropdown 加"设置"入口。

## Capabilities

### New Capabilities
<!-- 无 -->

### Modified Capabilities
- `web-frontend`: 表单精简（新建/编辑都高级折叠）、AvatarUploader 组件、Team/Agent 头像字段改上传、用户设置页 /settings。

## Impact

- **前端代码**：`web/src/components/AdvancedSection/`（新）、`web/src/components/AvatarUploader/`（新）、`web/src/pages/agents/AgentNew.tsx`、`web/src/components/team/AddModelForm.tsx`、`web/src/components/team/CreateTeamModal.tsx`、`web/src/pages/Teams/TeamSettings.tsx`、`web/src/pages/agents/tabs/ConfigTab.tsx`、`web/src/pages/Settings/index.tsx`（新用户设置页）、`web/src/app.tsx`（顶栏 dropdown 加"设置"）、`web/config/routes.ts`（/settings 路由）。
- **依赖**：`add-avatar-uploads`（POST /api/uploads + PATCH /api/auth/me avatar）、`add-password-auth`（PATCH /api/auth/me username+password）。
- **后端**：无。
