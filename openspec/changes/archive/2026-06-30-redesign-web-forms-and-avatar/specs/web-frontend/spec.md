## MODIFIED Requirements

### Requirement: Agent 创建向导

系统 SHALL 在 `/teams/:tid/agents/new` 提供 4 步向导（ProForm.StepsForm）创建 Agent，最后一步选择「保存草稿」或「保存并发布」。Step 3 的高级可选字段 SHALL 默认折叠在"高级选项"区内，降低入门负担。

#### Scenario: 步骤定义

- **WHEN** 进入向导
- **THEN** 4 步：
  - Step 1: 基本信息（name 必填 + description + avatar 上传 + visibility 单选）
  - Step 2: SOUL.md（Monaco 编辑器 + 「使用模板」下拉，"翻译助手"/"内容改写"等）
  - Step 3: 模型与能力（model 必选下拉主区 + 高级折叠区含 tool_groups + skills + mcp_servers + thinking_enabled + reasoning_effort + subagent_enabled + max_concurrent_subagents）
  - Step 4: 完成（预览 + 「保存草稿」/「保存并发布」按钮）

#### Scenario: 高级选项默认折叠

- **WHEN** 进入 Step 3
- **THEN** model 下拉在主区可见
- **AND** thinking_enabled/reasoning_effort/subagent_enabled/max_concurrent_subagents/capabilities SHALL 折叠在"高级选项 ▸"区内，默认收起
- **AND** 用户点击可展开

#### Scenario: 保存草稿

- **WHEN** 用户在 Step 4 点击「保存草稿」
- **THEN** 调 POST `/api/teams/{tid}/agents` (status=draft)
- **AND** 成功后跳 `/agents/{name}/config`

#### Scenario: 保存并发布

- **WHEN** 用户点击「保存并发布」
- **THEN** 依序 POST + POST `/publish`
- **AND** publish 成功后弹出「凭证一次性展示」Modal（含 SK + default Bearer Token）
- **AND** Modal 关闭后跳 `/agents/{name}/api`

### Requirement: ConfigTab 字段分组

系统 SHALL 在 ConfigTab 用 ProForm 实现 Agent 全配置编辑，按 spec 分组。可选高级分组 SHALL 默认折叠在"高级选项"区内（编辑也折叠，避免页面数据项太多），必填/常用分组主区可见。

#### Scenario: 分组结构

- **GIVEN** ConfigTab
- **THEN** 主区分组：基本信息（name 只读、description、avatar 上传）、SOUL.md（SoulEditor）、模型选择（model 下拉 + fallback 下拉）
- **AND** 高级折叠区分组（默认收起）：推理参数（thinking_enabled、reasoning_effort）、能力（CapabilitiesSelector）、子代理（subagent_enabled + max_concurrent_subagents）、extra_config（Monaco JSON）

#### Scenario: avatar 上传

- **WHEN** ConfigTab 渲染 avatar 字段
- **THEN** SHALL 使用 AvatarUploader 组件（上传），而非 URL 输入框

#### Scenario: visibility 不在 ConfigTab

- **GIVEN** visibility 改动需要 Admin 权限
- **WHEN** 进入 ConfigTab
- **THEN** SHALL NOT 展示 visibility 字段
- **AND** visibility 修改在 SettingsTab

#### Scenario: 保存按钮

- **WHEN** 用户点击「保存」
- **THEN** 调 PATCH `/api/agents/{name}`
- **AND** 成功 message.success("配置已保存")

## ADDED Requirements

### Requirement: 表单高级折叠统一模式

系统 SHALL 在所有创建/编辑表单（Agent 创建向导、模型创建、Team 创建、Agent ConfigTab、Team 设置）统一"必填/常用字段优先 + 高级可选字段折叠默认收起"模式，通过通用 `<AdvancedSection>` 组件实现视觉一致。新建与编辑均折叠高级项。

#### Scenario: 通用 AdvancedSection 组件

- **GIVEN** `<AdvancedSection title defaultOpen={false}>` 组件
- **WHEN** 表单渲染高级字段
- **THEN** SHALL 用 AdvancedSection 包裹，默认收起
- **AND** 标题可点击展开

#### Scenario: 必填项不折叠

- **WHEN** 表单渲染必填/常用字段
- **THEN** SHALL 在主区始终可见，不进 AdvancedSection

#### Scenario: 模型创建表单折叠

- **WHEN** 渲染 AddModelForm
- **THEN** 主区：name/provider/model_name/api_key/api_base_url
- **AND** 高级折叠：default_max_tokens/default_temperature/default_top_p/rate_limit_per_min/max_tokens_per_day/enabled

#### Scenario: Team 创建表单折叠

- **WHEN** 渲染 CreateTeamModal
- **THEN** 主区：name/display_name
- **AND** 高级折叠：description/avatar（上传）

### Requirement: AvatarUploader 组件

系统 SHALL 提供通用 `<AvatarUploader>` 组件，支持 Team/Agent/用户头像上传，调 `POST /api/uploads` 上传图片返回 URL 存入 avatar 字段。纯上传，不保留 URL 手填兜底。

#### Scenario: 组件 props

- **GIVEN** `<AvatarUploader value onChange shape size />`
- **THEN** shape 支持 circle（Team/用户头像）/ square（Agent 头像圆角方）
- **AND** size 可配

#### Scenario: 上传交互

- **WHEN** 用户点击头像右下角"+"覆盖层
- **THEN** 触发文件选择
- **AND** 上传中显示 loading
- **AND** 上传完成调 `POST /api/uploads`，拿回 url 调 `onChange(url)`

#### Scenario: 替换所有头像字段

- **WHEN** 渲染 Team/Agent 头像字段（CreateTeamModal/TeamSettings/AgentNew/ConfigTab）
- **THEN** SHALL 使用 AvatarUploader，SHALL NOT 渲染 URL 输入框

### Requirement: 用户设置页

系统 SHALL 在 `/settings`（hideInMenu）提供用户设置页，支持换头像、设/改用户名密码、改显示名，统一走 `PATCH /api/auth/me`。顶栏头像 dropdown"设置"项进入。

#### Scenario: 换头像

- **WHEN** 用户在 /settings 上传新头像
- **THEN** 调 `PATCH /api/auth/me` `{ avatar }`
- **AND** 成功后刷新 initialState.currentUser.avatar_url

#### Scenario: 设/改用户名密码

- **WHEN** 用户在 /settings 填用户名 + 密码提交
- **THEN** 调 `PATCH /api/auth/me` `{ username, password }`
- **AND** 已设用户名时回显当前用户名
- **AND** 用户名重名 409 显示"用户名已被占用"

#### Scenario: 改显示名

- **WHEN** 用户在 /settings 修改显示名提交
- **THEN** 调 `PATCH /api/auth/me` `{ display_name }`
- **AND** 成功后刷新 initialState.currentUser.display_name

#### Scenario: 顶栏入口

- **WHEN** 用户点击顶栏头像 dropdown 的"设置"项
- **THEN** 跳 `/settings`
