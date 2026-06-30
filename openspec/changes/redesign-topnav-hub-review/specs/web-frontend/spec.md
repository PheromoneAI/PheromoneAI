## MODIFIED Requirements

### Requirement: 路由结构

系统 SHALL 按以下路由组织页面：

```
/login                    ← 登录入口（用户名密码 + GitHub）
/auth/callback            ← 回调（接 JWT 后跳转）
/onboarding               ← 首次登录无 Team 时的引导
/teams                    ← Team 列表（顶部「团队」入口；登录后 redirect 到此）
/teams/:tid               ← redirect → /teams/:tid/overview
/teams/:tid/overview      ← Team 概览（统计 + 最近活动 + 快捷操作）
/teams/:tid/agents        ← Team 下 Agent 列表
/teams/:tid/members       ← Team 成员管理
/teams/:tid/models        ← Team 模型管理
/teams/:tid/usage         ← Team 用量（软依赖 add-team-usage-aggregation）
/teams/:tid/settings      ← Team 设置（owner）
/teams/:tid/agents/new    ← 创建 Agent（向导，不选 skill/mcp）
/agents/:name             ← Agent 详情（默认 Tab 切到配置）
  ├── /config             ← 配置 Tab
  ├── /test               ← 沙盒测试 Tab
  ├── /api                ← API 凭证管理 Tab
  ├── /logs               ← 调用日志 Tab
  ├── /eval               ← 评估面板 Tab
  │    ├── /scenarios     ← 场景列表
  │    ├── /scenarios/:sid  ← 场景编辑器
  │    ├── /runs/:rid     ← 运行详情
  │    └── /compare       ← 对比视图
  └── /settings           ← 可见性 / 配额 / 删除 Tab
/skills                   ← Skill Hub（顶部一级，全员浏览已发布）
/mcp-servers              ← MCP Hub（顶部一级，全员浏览已发布）
/admin                    ← 管理员控制台（仅 is_platform_admin，顶部不显示，靠头像左侧入口）
  ├── /teams              ← 跨 Team 管理
  ├── /users              ← 用户管理（封禁/删除/授 admin）
  ├── /skills             ← Skill 审核/下架
  └── /mcp-servers        ← MCP 审核/下架
/settings                 ← 账号设置（头像下拉进入，由 redesign-web-forms-and-avatar 实现）
/share/eval/:token        ← 评估报告分享页（无需登录）
```

#### Scenario: 路由守卫

- **WHEN** 用户访问受保护路由但 JWT 缺失或过期
- **THEN** 重定向到 `/login`
- **AND** 登录后跳回原路由

#### Scenario: 平台 Admin 路由

- **WHEN** 访问 `/admin/*` 但 `is_platform_admin=false`
- **THEN** 渲染 403 页面，附返回首页按钮

#### Scenario: Team 详情 redirect

- **WHEN** 访问 `/teams/:tid`
- **THEN** redirect 到 `/teams/:tid/overview`

#### Scenario: 登录后跳团队列表

- **WHEN** 已登录有 Team 的用户访问 `/teams` 或登录回调
- **THEN** 渲染团队列表页（卡片网格）
- **AND** 点某团队卡片跳 `/teams/:tid/overview`

#### Scenario: 0 团队引导

- **WHEN** 已登录无 Team 的用户
- **THEN** 跳 `/onboarding`

---

### Requirement: Agent 创建向导

系统 SHALL 在 `/teams/:tid/agents/new` 提供创建 Agent 向导。capabilities 部分 SHALL 只包含 tool_groups（继承全部开关 + web/file 多选），SHALL NOT 包含 skill / mcp_servers 选择（skill/mcp 在 Agent 详情配置 Tab 后绑）。

#### Scenario: 创建向导不选 skill/mcp

- **WHEN** 用户在创建向导填写 capabilities
- **THEN** SHALL 只显示 tool_groups 选择（继承全部开关 + web/file）
- **AND** SHALL NOT 显示 skills / mcp_servers 下拉
- **AND** 提交 `POST /api/teams/:tid/agents` 只带 tool_groups，不带 skills/mcp_servers

#### Scenario: 创建后后绑

- **WHEN** Agent 创建成功
- **THEN** 用户进入 Agent 详情配置 Tab 绑定 skill/mcp（见配置 Tab）

---

### Requirement: 配置 Tab

系统 SHALL 在 Agent 详情 `/agents/:name/config` 提供配置 Tab。保存时 SHALL 同时提交 tool_groups（`PATCH /api/agents/:name`）与 skill/mcp 绑定（`PUT /api/teams/:tid/agents/:name/skills` + `.../mcp-servers`）。初始值 SHALL 从 `GET /api/agents/:name` 回显的 `skills`/`mcp_servers` 填充。

#### Scenario: 保存提交绑定

- **WHEN** 用户在配置 Tab 修改 skills/mcp_servers 并保存
- **THEN** SHALL 调 `PUT /api/teams/:tid/agents/:name/skills`（skill_id 全量数组）
- **AND** SHALL 调 `PUT /api/teams/:tid/agents/:name/mcp-servers`（含 override_config）
- **AND** SHALL 调 `PATCH /api/agents/:name` 提交 tool_groups

#### Scenario: 回显已绑定项

- **WHEN** 进入配置 Tab
- **THEN** skills/mcp_servers 下拉 SHALL 从 `agent.skills`/`agent.mcp_servers`（后端 AgentResponse 回显）填充已选初始值
- **AND** 下拉选项过滤 `published AND enabled`

## ADDED Requirements

### Requirement: 顶部一级导航

系统 SHALL 在 ProLayout 顶部渲染 3 项一级导航（团队 / MCP Hub / Skill Hub），由 `routes.ts` 驱动。头像左侧 SHALL 渲染管理员入口（仅 `is_platform_admin` 可见，跳 `/admin`）。头像下拉 SHALL 承载账号设置（跳 `/settings`）+ 退出登录。

#### Scenario: 顶部 3 项导航

- **WHEN** 已登录用户进入任意业务页
- **THEN** 顶部渲染 3 项：团队 / MCP Hub / Skill Hub
- **AND** 当前所在大区高亮

#### Scenario: 管理员入口显隐

- **WHEN** `is_platform_admin=TRUE` 用户登录
- **THEN** 头像左侧渲染「管理员」入口，点击跳 `/admin`
- **AND** 非 Admin 用户 SHALL NOT 看到该入口

#### Scenario: 头像下拉

- **WHEN** 用户点击头像
- **THEN** 下拉含「账号设置」（跳 `/settings`）+「退出登录」
- **AND** SHALL NOT 包含 skill/mcp 入口

### Requirement: 工作空间侧栏

系统 SHALL 在 `/teams/:tid/*` 下通过 `menu.request` 异步拉取 `GET /api/teams` 生成侧栏：顶部工作空间切换器（当前 Team 名 + 切换下拉，切换跳 `/teams/:tid/overview`）+ 6 项 Team 内导航（概览/Agents/模型/成员/用量/设置，按权限显隐）。当前 tid 从 `location.pathname` 解析。

#### Scenario: 工作空间切换器

- **WHEN** 已登录用户在 `/teams/:tid/*` 下
- **THEN** 侧栏顶部渲染工作空间切换器，显示当前 Team 名 + 切换下拉
- **AND** 切换另一 Team → 跳 `/teams/:tid/overview`

#### Scenario: Team 内 6 项导航

- **WHEN** 已登录用户在 `/teams/:tid/*` 下
- **THEN** 侧栏渲染 6 项：概览/Agents/模型/成员/用量/设置
- **AND** 每项对应一级路由，当前页高亮
- **AND** 非管理员按权限隐藏不可见项（设置仅 owner）

#### Scenario: 路由表菜单隐藏

- **WHEN** ProLayout 渲染顶部菜单
- **THEN** Team 相关路由表项 SHALL `hideInMenu:true`
- **AND** 顶部 3 项由 routes.ts 驱动，团队内 6 项由 menu.request 生成

### Requirement: Skill Hub 页

系统 SHALL 在 `/skills` 提供 Skill Hub 页，全员可浏览已发布 Skill，登录用户可上传（待审核）。

#### Scenario: 已发布列表

- **WHEN** 用户访问 `/skills`「已发布」tab
- **THEN** 渲染卡片网格（name + 版本 + 来源 + 描述 + 查看详情）
- **AND** 数据来自 `GET /api/skills`（默认 published AND enabled）

#### Scenario: 我上传的

- **WHEN** 用户切到「我上传的」tab
- **THEN** 渲染 `GET /api/skills?scope=mine` 返回的本人全状态 Skill
- **AND** 每卡片显示状态标签（待审核/已发布/已驳回）
- **AND** pending 项可编辑/删除，published 项只读

#### Scenario: 上传 Skill

- **WHEN** 用户点「上传」按钮
- **THEN** 弹窗收集 SKILL.md 文件 + name/description/version
- **AND** 提交 `POST /api/skills`，上传后进「我上传的」待审核状态

### Requirement: MCP Hub 页

系统 SHALL 在 `/mcp-servers` 提供 MCP Hub 页，形态同 Skill Hub。上传弹窗收集 name/transport_type/command/url/headers 等配置。

#### Scenario: 已发布列表与上传

- **WHEN** 用户访问 `/mcp-servers`
- **THEN** 渲染已发布 MCP 卡片网格 + 「我上传的」tab + 上传弹窗
- **AND** 上传提交 `POST /api/mcp-servers`，进待审核

### Requirement: 管理员控制台页

系统 SHALL 在 `/admin/*`（仅 `is_platform_admin`）提供管理员控制台，含用户管理、Skill 审核、MCP 审核、跨 Team 管理。

#### Scenario: 用户管理

- **WHEN** Admin 访问 `/admin/users`
- **THEN** 渲染 ProTable（user_id/用户名/显示名/是否 admin/状态/创建时间）
- **AND** 操作：授予/撤销 admin、封禁（填原因）、删除

#### Scenario: Skill 审核

- **WHEN** Admin 访问 `/admin/skills`
- **THEN** 渲染待审核 + 全部 Skill
- **AND** 操作：查看详情、通过/驳回（填原因）、下架/上架、强制删除

#### Scenario: MCP 审核

- **WHEN** Admin 访问 `/admin/mcp-servers` 审核 pending 项
- **THEN** 调 `GET /api/admin/mcp-servers/:id/full` 看完整配置（含解密 headers）
- **AND** 操作：通过/驳回、下架/上架、强制删除

### Requirement: Team 详情 Tab 废弃

系统 SHALL 将原 `/teams/:tid` 的 Agent/成员/模型/设置 4 个 Tab 拆为独立路由页，原 antd Tabs 容器 `TeamDetail.tsx` 废弃。

#### Scenario: 独立路由页

- **GIVEN** Team 成员访问 `/teams/:tid/agents`
- **THEN** 渲染 Agent 列表页（AgentCard 网格 + 创建 Agent 按钮）
- **AND** 成员/模型页 owner/admin 可访问，设置页仅 owner

#### Scenario: Agent 列表占位

- **WHEN** 进入 `/teams/:tid/agents` 且 `GET /api/teams/{tid}/agents` 返回空数组
- **THEN** 展示「该 Team 暂无 Agent」+「创建 Agent」按钮
