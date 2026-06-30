# Implementation Tasks: redesign-web-forms-and-avatar

## 1. AdvancedSection 通用组件

- [ ] 1.1 新建 `web/src/components/AdvancedSection/index.tsx`：props title/children/defaultOpen=false，基于 antd Collapse 单面板
- [ ] 1.2 单元测试/快照

## 2. 表单精简

- [ ] 2.1 `AgentNew.tsx` Step 3：model 主区，thinking_enabled/reasoning_effort/subagent_enabled/max_concurrent_subagents/capabilities 进 AdvancedSection
- [ ] 2.2 `AddModelForm.tsx`：name/provider/model_name/api_key/api_base_url 主区，5 调参 + enabled 进 AdvancedSection
- [ ] 2.3 `CreateTeamModal.tsx`：name/display_name 主区，description/avatar 进 AdvancedSection
- [ ] 2.4 `ConfigTab.tsx`：基本信息/SOUL/模型选择主区，推理参数/能力/子代理/extra_config 进 AdvancedSection
- [ ] 2.5 `TeamSettings.tsx`：改名主区，危险操作保持可见不折叠

## 3. AvatarUploader 组件

- [ ] 3.1 新建 `web/src/components/AvatarUploader/index.tsx`：props value/onChange/shape(circle/square)/size
- [ ] 3.2 当前头像 + 右下角"+"覆盖层，点击触发文件选择，上传 loading
- [ ] 3.3 调 `POST /api/uploads`，拿回 url 调 onChange(url)
- [ ] 3.4 替换 CreateTeamModal/TeamSettings/AgentNew/ConfigTab 头像字段为 AvatarUploader，删 URL ProFormText

## 4. 用户设置页

- [ ] 4.1 新建 `web/src/pages/Settings/index.tsx`（/settings，hideInMenu）
- [ ] 4.2 换头像区块：AvatarUploader → PATCH /api/auth/me {avatar} → 刷新 initialState
- [ ] 4.3 设/改用户名密码区块：填用户名（已设回显）+ 密码 → PATCH /api/auth/me {username,password}，409 显示"用户名已被占用"
- [ ] 4.4 改显示名区块：PATCH /api/auth/me {display_name} → 刷新 initialState
- [ ] 4.5 `web/config/routes.ts` 加 /settings 路由
- [ ] 4.6 `web/src/app.tsx` 顶栏头像 dropdown 加"设置"项跳 /settings

## 5. 验证

- [ ] 5.1 `npm run typecheck` 0 error
- [ ] 5.2 `npm run lint` 改动文件 0 error
- [ ] 5.3 `npm run build` 通过
- [ ] 5.4 手动验证：各表单高级折叠默认收起 / 头像上传（依赖 add-avatar-uploads）/ 用户设置页换头像+设密（依赖 add-password-auth）+改显示名 / 顶栏入口
- [ ] 5.5 `openspec validate redesign-web-forms-and-avatar --strict` 通过
