## MODIFIED Requirements

### Requirement: 路由结构

系统 SHALL 按以下路由组织页面：

```
/login                    ← 登录入口（用户名密码 + GitHub）
/auth/callback            ← 回调（接 JWT 后跳转）
/onboarding               ← 首次登录无 Team 时的引导
/teams                    ← Team 列表（"全部团队"入口；登录后 redirect 首个 Team 概览）
/teams/:tid               ← redirect → /teams/:tid/overview
/teams/:tid/overview      ← Team 概览（统计 + 最近活动 + 快捷操作）
/teams/:tid/agents        ← Team 下 Agent 列表
/teams/:tid/members       ← Team 成员管理
/teams/:tid/models        ← Team 模型管理
/teams/:tid/usage         ← Team 用量（全员可看）
/teams/:tid/settings      ← Team 设置（owner）
/teams/:tid/agents/new    ← 创建 Agent（向导）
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
/admin                    ← 平台管理员视图（仅 is_platform_admin）
  ├── /teams              ← 跨 Team 列表
  ├── /skills             ← Skill 注册表管理
  └── /mcp-servers        ← MCP Server 注册表管理
/share/eval/:token        ← 评估报告分享页（无需登录）
/settings                 ← 用户设置页（换头像 / 设用户名密码 / 改显示名，见 redesign-web-forms-and-avatar）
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

#### Scenario: 登录后跳首个 Team 概览

- **WHEN** 已登录有 Team 的用户访问 `/teams`
- **THEN** redirect 到首个 Team 的 `/teams/:tid/overview`

#### Scenario: 0 团队引导

- **WHEN** 已登录无 Team 的用户
- **THEN** 跳 `/onboarding`

### Requirement: Team 详情 Tab

系统 SHALL 将原 `/teams/:tid` 的 Agent / 成员 / 模型 / 设置 4 个 Tab 拆为独立路由页（`/teams/:tid/agents`、`/members`、`/models`、`/settings`），按权限隐藏不可见项。原 antd Tabs 容器 `TeamDetail.tsx` 废弃。

#### Scenario: 独立路由页

- **GIVEN** Team 成员访问 `/teams/:tid/agents`
- **THEN** 渲染 Agent 列表页（AgentCard 网格 + 创建 Agent 按钮）
- **AND** 成员 / 模型页在 owner/admin 可访问（路由 access 控制）
- **AND** 设置页仅 owner 可访问

#### Scenario: Agent 列表占位

- **WHEN** 进入 `/teams/:tid/agents` 且 GET `/api/teams/{tid}/agents` 返回空数组
- **THEN** 展示「该 Team 暂无 Agent」+「创建 Agent」按钮

#### Scenario: Agent 卡片

- **WHEN** Agent 列表非空
- **THEN** 渲染 AgentCard：状态徽章、可见性 Tag、name、description、今日调用占位、操作菜单

## ADDED Requirements

### Requirement: 工作空间导航

系统 SHALL 在 ProLayout 侧栏提供"工作空间切换器 + Team 内导航"模式，通过 `menu.request` 异步拉取 Team 列表动态生成菜单，使任何角色（含非平台管理员的普通成员）进入后都有完整导航与首屏内容，避免侧栏留白。

#### Scenario: 工作空间切换器

- **WHEN** 已登录用户进入任意 Team 子页
- **THEN** 侧栏顶部渲染"工作空间切换器"，显示当前 Team 名 + 切换下拉
- **AND** 切换选择另一 Team → 跳 `/teams/:tid/overview`
- **AND** 切换器数据来自 `GET /api/teams`（menu.request 异步拉取）

#### Scenario: Team 内导航

- **WHEN** 已登录用户在 `/teams/:tid/*` 下
- **THEN** 侧栏渲染当前 Team 的 6 项导航：概览 / Agents / 模型 / 成员 / 用量 / 设置
- **AND** 每项对应一级路由，点击跳对应 `/teams/:tid/{子页}`
- **AND** 当前所在页高亮

#### Scenario: 非平台管理员导航完整

- **WHEN** 非平台管理员（普通 Team 成员）登录
- **THEN** 侧栏仍有完整 Team 内导航（概览/Agents/模型/成员/用量/设置，按权限显隐）
- **AND** SHALL NOT 因非管理员而侧栏只剩单项留白

#### Scenario: 平台管理员额外项

- **WHEN** 平台管理员登录
- **THEN** 侧栏底部额外渲染"平台管理"项（`/admin/teams`，access:canPlatformAdmin）
- **AND** 非平台管理员该项隐藏

#### Scenario: 路由表菜单隐藏

- **WHEN** ProLayout 渲染菜单
- **THEN** Team 相关路由表项 SHALL `hideInMenu:true`
- **AND** 菜单完全由 `menu.request` 动态生成，避免与路由表静态菜单双重

### Requirement: Team 概览页

系统 SHALL 在 `/teams/:tid/overview` 提供 Team 概览页，展示统计卡片、最近活动、快捷操作，使首屏不空。

#### Scenario: 统计卡片

- **WHEN** 访问 `/teams/:tid/overview`
- **THEN** 渲染统计卡片：Agents 数、成员数、模型数、本月调用
- **AND** 数据来自 `GET /api/teams/:tid/agents`/members/models + usage 端点

#### Scenario: 最近活动

- **WHEN** 概览页渲染
- **THEN** 展示最近 N 条 Team 内 runs（按 team 聚合）

#### Scenario: 快捷操作

- **WHEN** 概览页渲染
- **THEN** 提供"新建 Agent"/"邀请成员"快捷按钮

### Requirement: Team 用量页

系统 SHALL 在 `/teams/:tid/usage` 提供用量页（Team Member 以上全员可看），展示 Team 维度用量聚合，数据来自 `GET /api/teams/:tid/usage`（依赖 `add-team-usage-aggregation`）。

#### Scenario: 用量展示

- **WHEN** Team 成员访问 `/teams/:tid/usage`
- **THEN** 渲染总量卡片（总调用数、总 token）+ 各 Agent 调用排名 + 趋势图（@ant-design/charts）
- **AND** 数据来自 `GET /api/teams/:tid/usage`

#### Scenario: 空 Team

- **WHEN** Team 无 Agent
- **THEN** 渲染空状态（总调用 0），非报错
