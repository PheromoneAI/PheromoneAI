## Context

AgentNew 是 4 步 StepsForm，Step 3 全部可选偏高级。AddModelForm 是 DrawerForm，10 字段平铺。CreateTeamModal 字段少但风格不统一。ConfigTab 编辑表单 6 分组全铺。所有头像字段是 ProFormText URL 输入框。用户头像来自 GitHub OAuth 无法换。无用户设置页。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.3、§3.4、§3.5。

## Goals / Non-Goals

**Goals:**
- 所有创建/编辑表单统一"必填优先 + 高级折叠默认收起"。
- AvatarUploader 组件，Team/Agent/用户头像上传。
- 用户设置页（换头像 + 设用户名密码 + 改显示名）。
- 编辑也折叠（避免数据项太多）。

**Non-Goals:**
- 图片裁剪/压缩。
- URL 手填兜底（纯上传）。
- 后端上传/设密端点（`add-avatar-uploads`/`add-password-auth`）。

## Decisions

### 决策 1：抽 AdvancedSection 通用折叠容器

- `web/src/components/AdvancedSection/`：props `title`/`children`/`defaultOpen=false`。基于 antd Collapse 单面板。
- **理由**：所有表单复用，视觉一致。

### 决策 2：新建折叠、编辑也折叠

- 用户明确：编辑也折叠，避免页面数据项太多。
- 高级项默认收起，用户按需展开。必填/常用项始终主区可见。

### 决策 3：各表单高级项划分

- **AgentNew Step 3**：model_name 主区；thinking_enabled/reasoning_effort/subagent_enabled/max_concurrent_subagents/capabilities 进 AdvancedSection。
- **AddModelForm**：name/provider/model_name/api_key/api_base_url 主区；default_max_tokens/default_temperature/default_top_p/rate_limit_per_min/max_tokens_per_day/enabled 进 AdvancedSection。
- **CreateTeamModal**：name/display_name 主区；description/avatar 进 AdvancedSection。
- **ConfigTab**：基本信息/SOUL/模型选择主区；推理参数/能力/子代理/extra_config 进 AdvancedSection。
- **TeamSettings**：改名主区；删除等危险操作保持可见（不折叠危险操作）。

### 决策 4：AvatarUploader 组件

- props：`value`/`onChange`/`shape`（circle/square）/`size`。
- 交互：当前头像 + 右下角"+"覆盖层 → 文件选择 → 上传 loading → `onChange(url)`。
- 调 `POST /api/uploads`，拿回 url 存表单字段。纯上传，无 URL 手填。

### 决策 5：用户设置页 /settings

- hideInMenu，顶栏头像 dropdown"设置"项进入。
- 三个区块：换头像（AvatarUploader → PATCH /api/auth/me avatar）、设/改用户名密码（PATCH /api/auth/me username+password，已设回显）、改显示名（PATCH /api/auth/me display_name）。
- 成功后刷新 initialState.currentUser。

### 决策 6：avatar 字段纯上传

- 所有头像字段（Team/Agent）换 AvatarUploader，删 URL ProFormText。不保留手填兜底（用户明确）。

## Risks / Trade-offs

- [折叠隐藏必填项] → 必填项不进折叠，只折叠可选高级项；折叠不改变校验。
- [AvatarUploader 依赖上传端点] → apply 顺序保证 `add-avatar-uploads` 先合并。
- [用户设置页设密依赖密码后端] → apply 顺序保证 `add-password-auth` 先。

## Migration Plan

无后端。部署：前端构建。回滚还原表单 + 删组件。

## Open Questions

无。
