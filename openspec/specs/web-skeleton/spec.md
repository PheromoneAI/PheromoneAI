# web-skeleton Specification

## Purpose
TBD - created by archiving change bootstrap-web-skeleton. Update Purpose after archive.
## Requirements
### Requirement: 基于 Ant Design Pro V6 的前端栈

系统 SHALL 采用 Ant Design Pro V6 作为前端基础框架，技术栈：React 19 + antd v6 + Umi 4 + TypeScript 5.6+ + pnpm 9+ + Node 20 LTS。

#### Scenario: 关键依赖版本

- **GIVEN** `web/package.json`
- **THEN** dependencies 至少含：
  - `react@19.x` 和 `react-dom@19.x`
  - `antd@6.x`、`@ant-design/icons@5.x`
  - `@ant-design/pro-components@2.x`（ProLayout / ProTable / ProForm / ProDescriptions / ProCard）
  - `@umijs/max@4.x`
  - `@tanstack/react-query@5.x`
  - `dayjs@1.x`
- **AND** devDependencies 含 `typescript@5.6.x`、`prettier`、`eslint`

#### Scenario: Node / 包管理器锁定

- **WHEN** 仓库初始化
- **THEN** 存在 `web/.nvmrc` 指定 `20`（Node 20 LTS）
- **AND** 提交 `web/pnpm-lock.yaml`
- **AND** SHALL NOT 同时存在 `package-lock.json` 或 `yarn.lock`

### Requirement: Umi 配置约束

系统 SHALL 通过 Umi 4 的 `.umirc.ts` 和 `config/` 目录管理配置，路由 / 代理 / 主题 / 权限 / Mock 集中声明。

#### Scenario: 基础配置项

- **GIVEN** `web/.umirc.ts` 或 `web/config/config.ts`
- **THEN** 至少配置：
  - `antd`：开启（按需加载 + 主题 Token）
  - `request`：开启（基于 axios 的统一请求封装）
  - `access`：开启（权限路由）
  - `initialState`：开启（getInitialState 全局初始化）
  - `layout`：开启（ProLayout 自动注入）
  - `model`：开启（@umijs/max 局部 model）

#### Scenario: 开发代理

- **GIVEN** `config/proxy.ts`
- **THEN** dev 环境代理：
  - `/api/*` → `http://localhost:8001`
  - `/share/*` → `http://localhost:8001`

#### Scenario: 构建产物

- **WHEN** `pnpm build`
- **THEN** 输出 `web/dist/` 目录含 HTML / JS / CSS
- **AND** 启用 sourcemap

### Requirement: ProLayout 统一布局

系统 SHALL 使用 Pro V6 的 ProLayout 作为所有业务页面的统一容器，提供侧边菜单 + 顶部导航 + 面包屑 + 用户下拉。

#### Scenario: ProLayout 配置

- **GIVEN** `src/app.tsx` 中的 `layout` 函数
- **THEN** 返回 ProLayoutProps，至少含：
  - `title: 'pheromoneai'`
  - `logo`：本地 logo.svg
  - `navTheme: 'light'`（避免深色 AI 味）
  - `layout: 'mix'`（顶栏 + 侧栏混合）
  - `colorPrimary: '#1677FF'`
  - `siderWidth: 220`

#### Scenario: 用户头像下拉

- **WHEN** 登录后
- **THEN** ProLayout 右上角显示头像 + display_name
- **AND** 下拉菜单含「个人设置」「退出登录」

### Requirement: 权限系统

系统 SHALL 通过 Umi 的 `access` 插件实现路由权限控制，定义在 `src/access.ts`，路由配置通过 `access` 字段引用。

#### Scenario: 权限定义

- **GIVEN** `src/access.ts` 默认导出 access 函数
- **THEN** 至少返回以下权限点：
  - `canPlatformAdmin: bool`（取决于 currentUser.is_platform_admin）
  - `canEditTeam(route)`：当前用户在该 Team 是否 owner/admin
  - `canEditAgent(route)`：当前用户在该 Agent 是否 admin/write

#### Scenario: 路由权限失败处理

- **WHEN** 用户访问 access=false 的路由
- **THEN** Umi 自动渲染 403 页面
- **AND** SHALL NOT 暴露被保护页面内容

### Requirement: 全局请求封装

系统 SHALL 通过 Umi `request` 配置统一 axios 请求拦截器，自动注入 JWT、401 自动跳登录、错误响应统一 message 提示。

#### Scenario: JWT 自动注入

- **GIVEN** request 拦截器
- **WHEN** 任意 API 调用
- **THEN** 自动从 localStorage 读 JWT 并加 `Authorization: Bearer <jwt>` 头

#### Scenario: 401 自动跳转

- **WHEN** API 响应 401
- **THEN** 清除本地 JWT
- **AND** `history.push('/login')`
- **AND** 抛出错误供调用方 catch

#### Scenario: 业务错误响应

- **WHEN** API 响应 4xx/5xx（非 401），body 含 `{error, message}`
- **THEN** 通过 AntD message.error 提示 message 字段
- **AND** 抛出 ResponseError 让 React Query 标记 query 失败

### Requirement: TanStack Query 集成

系统 SHALL 引入 TanStack Query v5 管理服务端态，全局 QueryClient 配置统一 defaultOptions。

#### Scenario: QueryClient 配置

- **GIVEN** `src/app.tsx` 提供 QueryClientProvider
- **THEN** defaultOptions 含：
  - `queries.staleTime`: 30_000 (30s)
  - `queries.retry`: 1
  - `queries.refetchOnWindowFocus`: false
  - `mutations.retry`: 0

#### Scenario: 与 Umi model 分工

- **GIVEN** 状态管理
- **THEN** 服务端 API 数据用 TanStack Query
- **AND** 纯客户端 UI 态（如折叠面板状态）用 Umi model
- **AND** SHALL NOT 在 Umi model 中同步服务端态

### Requirement: useSSE Hook

系统 SHALL 在 `src/hooks/useSSE.ts` 实现统一的 SSE 消费 Hook，封装 EventSource 生命周期。

#### Scenario: API 签名

- **WHEN** 业务组件调用 `useSSE(url, options)`
- **THEN** 返回 `{ events: T[]; status; close }`
- **AND** options 支持 `onEvent`、`onError`、`enabled` 三个字段

#### Scenario: 自动重连

- **WHEN** 网络断开
- **THEN** EventSource 浏览器原生重连
- **AND** 重连时自动携带 `Last-Event-ID`（由后端响应注入的 id 决定）

#### Scenario: unmount 清理

- **WHEN** 组件 unmount
- **THEN** 自动 close 连接，避免内存泄漏

### Requirement: 主题与配色

系统 SHALL 在 `config/theme.ts` 定制 antd Token 实现简洁专业、符合国内审美的视觉风格。

#### Scenario: 主色与功能色

- **GIVEN** theme 配置
- **THEN** Token 含：
  - `colorPrimary: '#1677FF'`
  - `colorSuccess: '#22C55E'`
  - `colorWarning: '#F59E0B'`
  - `colorError: '#EF4444'`
  - `colorBgLayout: '#F5F7FA'`
  - `colorBorder: '#EBEEF5'`
  - `borderRadius: 6`
  - `fontFamily`: 系统中文字体优先

#### Scenario: 不使用紫色 / 渐变背景

- **GIVEN** 全局样式
- **THEN** SHALL NOT 使用紫色系（避免 AI 产品同质化）
- **AND** SHALL NOT 在 ProLayout 顶栏 / 侧栏使用渐变背景

#### Scenario: 默认 navTheme=light

- **WHEN** ProLayout 渲染
- **THEN** 默认浅色主题（不强制深色 dark mode）
- **AND** 用户可在头像下拉「个人设置」中切换 dark mode（v0.1 可不开放，v0.2 加）

### Requirement: 页面布局统一

系统 SHALL 让所有业务页面遵循统一布局模式：ProPageContainer + ProTable / ProForm / ProDescriptions。

#### Scenario: 列表页布局

- **GIVEN** 任意列表页（如 Agent 列表、Team 列表）
- **THEN** 顶部 ProPageContainer 提供标题 + 面包屑 + 操作按钮
- **AND** 内容区使用 ProTable，含：搜索表单、Table、刷新 / 列设置 / 全屏工具栏

#### Scenario: 表单页布局

- **GIVEN** 任意编辑表单
- **THEN** 使用 ProForm 或 ModalForm / DrawerForm
- **AND** 字段必有 label，关键字段必有 tooltip / extra 说明
- **AND** 表单字段尽量有合理默认值

#### Scenario: 详情页布局

- **GIVEN** 任意详情展示
- **THEN** 使用 ProDescriptions
- **AND** 按区块（基本信息 / 配置 / 统计 / 操作）分组

### Requirement: Mock 数据

系统 SHALL 通过 Umi 内置 Mock 能力，在 `web/mock/` 目录提供假数据，让前端可独立于后端开发。

#### Scenario: Mock 文件组织

- **GIVEN** `web/mock/`
- **THEN** 至少存在 `auth.ts`（Mock `/api/auth/me` 与 `/api/auth/callback`）
- **AND** 后续 web proposal 按模块添加 mock 文件

#### Scenario: 生产构建禁用 Mock

- **WHEN** `pnpm build`
- **THEN** Mock 文件不打入构建产物
- **AND** 生产仅走真实后端

### Requirement: 脚本与 Make 集成

系统 SHALL 在 `web/package.json` 提供标准脚本，并与项目根 Makefile 集成。

#### Scenario: package.json scripts

- **GIVEN** `web/package.json`
- **THEN** 至少含：
  - `dev`: `max dev` 或 `umi dev`
  - `build`: `max build` 或 `umi build`
  - `preview`: `max preview`
  - `lint`: `eslint .`
  - `format`: `prettier --write src`
  - `typecheck`: `tsc --noEmit`

#### Scenario: Makefile

- **WHEN** 项目根运行 `make web-build`
- **THEN** 执行 `cd web && pnpm build`
- **AND** 同 `web-install` / `web-lint` / `web-dev`

### Requirement: TypeScript 严格模式

系统 SHALL 启用 TypeScript strict 模式，禁止 any 蔓延。

#### Scenario: tsconfig

- **GIVEN** `web/tsconfig.json`
- **THEN** compilerOptions 含：
  - `strict: true`
  - `noUnusedLocals: true`
  - `noUnusedParameters: true`
  - `noUncheckedIndexedAccess: true`
- **AND** 路径别名 `@/*` → `src/*`

#### Scenario: typecheck CI

- **WHEN** CI 跑 `pnpm typecheck`
- **THEN** 任何 TS 错误使 CI 失败

