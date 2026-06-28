# Spec Delta: web-frontend

## ADDED Requirements

### Requirement: 状态管理库调整为 Umi model

系统 SHALL 使用 `@umijs/max` 内置 `model` 作为客户端态管理库（替代 Zustand），TanStack Query 继续负责服务端态。

#### Scenario: model 定义

- **GIVEN** `src/models/auth.ts`
- **THEN** 使用 Umi `model` 定义：
```typescript
export default function authModel() {
  const [user, setUser] = useState<User | null>(null);
  const [jwt, setJwt] = useState<string | null>(() => localStorage.getItem('jwt'));
  const setAuth = (token: string) => { localStorage.setItem('jwt', token); setJwt(token); };
  const logout = () => { localStorage.removeItem('jwt'); setJwt(null); setUser(null); };
  return { user, jwt, isPlatformAdmin: !!user?.is_platform_admin, setUser, setAuth, logout };
}
```

#### Scenario: 服务端态走 TanStack Query

- **GIVEN** 所有 API 数据
- **THEN** 使用 useQuery / useMutation
- **AND** SHALL NOT 通过 Umi model 缓存服务端数据

### Requirement: 路由 access 控制

系统 SHALL 通过 Umi 4 的 `access.ts` 配置基于 `is_platform_admin` 与动态 Team 角色的路由权限，未授权访问跳 403。

#### Scenario: access function

- **WHEN** Umi 启动
- **THEN** `src/access.ts` 导出：
```typescript
export default function access(initialState) {
  return {
    platform_admin: !!initialState?.user?.is_platform_admin,
  };
}
```

#### Scenario: /admin/* 路由保护

- **WHEN** 路由配置 `access: 'platform_admin'`
- **AND** 用户 is_platform_admin = false
- **THEN** Umi 渲染默认 403 页 + 「返回首页」按钮
- **AND** ProLayout 菜单中该项自动隐藏

#### Scenario: Team 角色动态

- **GIVEN** 团队角色由 useTeamDetail 返回的 role 字段决定
- **WHEN** 页面级判断
- **THEN** 在组件内 useQuery 拿 role 直接判断，不通过全局 access function

### Requirement: AntD theme token 应用

系统 SHALL 通过 `layout.theme.token` 应用全局设计 token，符合中后台审美 + 中文字体优先。

#### Scenario: theme token

- **WHEN** Umi `runtimeLayoutConfig`
- **THEN** 设置：
  - colorPrimary: `#1677FF`
  - colorSuccess: `#22C55E`
  - colorWarning: `#F59E0B`
  - colorError: `#EF4444`
  - borderRadius: 6
  - fontFamily: `-apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", Arial, sans-serif`

#### Scenario: 全局样式

- **GIVEN** `src/global.less`
- **THEN** 含：
  - body background: `#F5F7FA`
  - 卡片 1px border `#EBEEF5`
  - Table 默认 size="middle"
- **AND** SHALL NOT 引入 Inter / Roboto 字体（系统字体已够）

### Requirement: 登录与 OIDC 回调流程

系统 SHALL 在 Login 页提供 GitHub OIDC 入口，回调页解析 token 后按 onboarding 状态跳转。

#### Scenario: Login 入口

- **WHEN** 访问 `/login`
- **THEN** 渲染居中卡片，含「使用 GitHub 登录」按钮
- **AND** 点击 → `window.location.href = '/api/auth/github/start'`

#### Scenario: AuthCallback 处理

- **WHEN** 浏览器到达 `/auth/callback?token=<jwt>`
- **THEN** 前端依序：
  1. 调 `useAuthStore.setAuth(token)` 持久化
  2. fetch `/api/auth/me` 拿 user info 写入 model
  3. fetch `/api/onboarding` 判断 has_team
  4. has_team=true → 跳 `/teams`；false → 跳 `/onboarding`

#### Scenario: 已登录访问 /login

- **WHEN** 已登录用户访问 `/login`
- **THEN** 自动 redirect `/teams`（不展示登录页）

### Requirement: Onboarding 引导

系统 SHALL 在 `/onboarding` 提供「创建 Team」+「等待邀请」两选项卡片。

#### Scenario: 创建 Team 入口

- **WHEN** 用户点击「创建 Team」
- **THEN** 打开 CreateTeamModal
- **AND** 提交成功后跳 `/teams/{new_team_id}`

#### Scenario: 等待邀请说明

- **WHEN** 用户点击「等待邀请」
- **THEN** 展示说明文字："联系你的同事或管理员把你加入 Team"
- **AND** 提供「已加入，刷新」按钮，点击后再调 `/api/onboarding` 检查

### Requirement: Team 列表 ProList 卡片

系统 SHALL 在 `/teams` 用 ProList 渲染当前用户所属 Team 卡片，含 role 徽章与统计。

#### Scenario: 卡片字段

- **WHEN** 渲染 TeamCard
- **THEN** 含：avatar、name、role Tag（owner=蓝/admin=绿/member=灰）、description（max 60 字）、`{member_count} 成员 · {agent_count} Agents`、updated_at

#### Scenario: 创建 Team 按钮

- **WHEN** 列表顶部
- **THEN** 提供「创建 Team」按钮，点击打开 ModalForm
- **AND** 任意用户可见（不需要权限）

#### Scenario: 点击卡片跳转

- **WHEN** 点击卡片正文
- **THEN** 路由跳 `/teams/{team_id}`

### Requirement: Team 详情 Tab

系统 SHALL 在 `/teams/:tid` 提供 Agent / 成员 / 模型 / 设置 4 个 Tab，按权限隐藏不可见项。

#### Scenario: Tab 列表

- **GIVEN** Team 成员
- **THEN** 默认 Tab = Agent
- **AND** 成员 / 模型 Tab 在 owner/admin 可见
- **AND** 设置 Tab 仅 owner 可见

#### Scenario: Agent Tab 占位

- **WHEN** 进入 Agent Tab 且 GET `/api/teams/{tid}/agents` 返回空数组
- **THEN** 展示「该 Team 暂无 Agent」+「创建 Agent」按钮
- **AND** Phase 5 add-agent-crud-lifecycle 部署后真实数据接入

#### Scenario: Agent 卡片

- **WHEN** Agent 列表非空
- **THEN** 渲染 AgentCard：状态徽章、可见性 Tag、name、description、今日调用占位、操作菜单

### Requirement: Team 成员管理 ProTable

系统 SHALL 在 `/teams/:tid/members` 用 ProTable 展示成员，提供添加 / 改角色 / 移除操作。

#### Scenario: 列定义

- **WHEN** 渲染 ProTable
- **THEN** 列：avatar+login、role 下拉、joined_at、操作
- **AND** owner 可改角色 / 移除
- **AND** admin 可添加 / 移除（不可改角色）

#### Scenario: 添加成员

- **WHEN** 点击「添加成员」
- **THEN** 打开 ModalForm 含 user_id + role 下拉
- **AND** 提示 "user_id 形如 u_xxxx，从用户登录信息获取"

#### Scenario: 改角色保护

- **WHEN** 唯一 Owner 自降级
- **THEN** 后端返回 409 last_owner
- **AND** 前端 message.error("无法降级，请先指派新 Owner")

### Requirement: Team 模型管理 ProTable

系统 SHALL 在 `/teams/:tid/models` 提供模型 CRUD，API Key 加密展示（仅 prefix）。

#### Scenario: 列定义

- **WHEN** 渲染 ProTable
- **THEN** 列：name、provider、model_name、api_key_preview、状态、操作

#### Scenario: 添加模型 Drawer

- **WHEN** 点击「添加模型」
- **THEN** 打开 DrawerForm
- **AND** 字段：name、provider 下拉、model_name、api_base_url、api_key (密码框)、默认参数
- **AND** 关键字段含 tooltip：
  - api_key: "API Key 加密存储，仅创建时输入一次"
  - rate_limit_per_min: "可选，每分钟最多调用次数"

#### Scenario: 编辑模型

- **WHEN** 点击编辑
- **THEN** Drawer 字段相同
- **AND** api_key 标签改为 "重置 API Key"，留空不修改

#### Scenario: 删除引用检查

- **WHEN** 删除被 Agent 引用的模型
- **AND** 后端返回 409 model_in_use
- **THEN** 前端弹窗列出引用 Agent + 提示先迁移

### Requirement: AdminTeams 跨 Team 视图

系统 SHALL 在 `/admin/teams` 提供平台 Admin 跨 Team 列表，仅 is_platform_admin 可访问。

#### Scenario: 路由保护

- **WHEN** is_platform_admin=false 访问 `/admin/teams`
- **THEN** 渲染 403 页

#### Scenario: 列定义

- **WHEN** 渲染 ProTable
- **THEN** 列：team_id、name、member_count、agent_count、created_at、操作
- **AND** 顶部搜索 q + include_deleted 开关

#### Scenario: 指派 Owner

- **WHEN** 点击「指派 Owner」
- **THEN** 弹窗输入 user_id
- **AND** POST `/api/admin/teams/{tid}/owner`
- **AND** 成功后 message.success

### Requirement: HTTP 客户端 Umi request

系统 SHALL 使用 Umi `request` 作为 HTTP 客户端，统一注入 JWT 与错误处理。

#### Scenario: 请求拦截

- **WHEN** 发起任意 `/api/*` 请求
- **THEN** 自动添加 `Authorization: Bearer <jwt>`（从 localStorage 取）

#### Scenario: 401 处理

- **WHEN** 任意响应 401
- **THEN** clearAuth + message.error("登录已过期") + redirect `/login`

#### Scenario: 4xx 业务错误

- **WHEN** 响应 4xx 且 body 含 `{error, message}`
- **THEN** message.error(body.message)

#### Scenario: 5xx 服务器错误

- **WHEN** 响应 5xx
- **THEN** message.error("服务器繁忙，请稍后重试")

#### Scenario: SSE 不走 request

- **WHEN** 需要 SSE 流式（沙盒 / eval 进度）
- **THEN** 直接使用 EventSource 或 fetch+stream，不通过 Umi request
- **AND** Auth 头自行注入

### Requirement: 服务端态 hooks 命名

系统 SHALL 在 `src/services/api/{module}.ts` 提供 `useXxx` / `useXxxMutation` 风格 hook，invalidate cache 在 mutation onSuccess 触发。

#### Scenario: hook 命名

- **GIVEN** team API
- **THEN** 提供：
  - useTeamList()
  - useTeamDetail(tid)
  - useCreateTeam()
  - useUpdateTeam(tid)
  - useDeleteTeam(tid)
- **AND** mutation hook 返回 `{ mutate, isLoading, isError }`

#### Scenario: invalidate 时机

- **WHEN** useCreateTeam onSuccess
- **THEN** queryClient.invalidateQueries(['teams'])
- **AND** 列表自动刷新

### Requirement: 中文文案与字体

系统 SHALL 在 v0.1 使用中文文案（不引入 i18n 库），字体栈优先系统中文字体。

#### Scenario: 文案常量

- **WHEN** 组件内使用文案
- **THEN** 集中在 `src/locales/zh-CN.ts` 常量文件
- **AND** SHALL NOT 直接硬编码（便于后续 i18n）

#### Scenario: 字体栈

- **GIVEN** 全局 theme
- **THEN** fontFamily 优先 `"PingFang SC", "Hiragino Sans GB", "Microsoft YaHei"`
- **AND** 不引入 Inter / Roboto / Noto Sans
