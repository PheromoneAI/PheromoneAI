# Change: 前端骨架（Ant Design Pro V6 + Umi 4）

## Why

pheromoneai 是中后台管理界面，需要：界面统一专业、功能开箱即用（Layout / 菜单 / 权限 / 面包屑 / 国际化）、符合国内用户审美、组件丰富、AI 友好。

**不自己从 Vite + React 拼装骨架**，而是直接采用蚂蚁集团 **Ant Design Pro V6**（2026 发布的全新版本），它是国内中后台事实标准方案，提供完整的脚手架 + 设计语言 + 业务组件（ProComponents），让我们专注业务而非基础设施。

## What Changes

- 新增能力 `web-skeleton`：基于 Ant Design Pro V6 的前端工程骨架
- 选用 **Ant Design Pro V6**（脚手架 + 解决方案）
- 选用 **antd v6.x**（最新主线，AI 友好的设计系统，Token + 语义化结构）
- 选用 **React 19**（v19 已 stable，AntD v6 已完整兼容）
- 选用 **Umi 4**（蚂蚁前端框架，路由 + 数据流 + 构建一体化）
- 选用 **utoo**（Pro V6 集成的新构建工具，比 Vite 快 42%）作为构建工具，开发期 webpack 5 兼容
- 选用 **TypeScript 5.6+** strict 模式
- 选用 **pnpm 9+** 作为包管理
- 选用 **ProComponents**（ProLayout、ProTable、ProForm、ProDescriptions）减少 80% 列表/表单代码量
- 选用 **TanStack Query v5** 做服务端态（Umi 自带的 `@umijs/max` model 仅用于简单的本地态）
- 内置完整的 **权限 / 菜单 / 面包屑 / 国际化 / Mock / 主题切换** 解决方案
- 提供统一 `request`（Umi 内置基于 axios 的请求封装，自动 JWT 注入 + 401 跳转）
- 提供 `useSSE` Hook（自实现，AntD Pro 无对应方案）
- AntD Pro 标准目录布局，业务页放 `src/pages/`，菜单走 `config/routes.ts`

## Impact

- 影响 spec：新增 `web-skeleton`
- 影响代码（全部在 `web/` 目录）：
  - `web/package.json`、`pnpm-lock.yaml`、`tsconfig.json`、`.umirc.ts`、`config/`、`mock/`
  - `web/src/`：app.tsx（全局配置）、`access.ts`（权限定义）、layouts、pages、components、services、hooks
  - `web/src/global.less`：自定义主题 token 覆盖
- 影响构建：CI proposal 加 web build 步骤
- 影响交互设计：所有页面遵循 ProLayout 模式（侧边菜单 + 顶部 breadcrumb + 内容区）

## Dependencies

- `bootstrap-go-monorepo`（仓库根存在）
- `bootstrap-config-and-logging`（决定 API 路径前缀 `/api`）
- `bootstrap-http-server`（CORS 允许 web dev origin）

## Non-goals

- 不实现业务页面（Team 列表、Agent 详情等由后续 web proposal 写）
- 不引入 Storybook（ProComponents 已自带文档与示例）
- 不实现 i18n（v0.1 中文为主，AntD Pro 国际化能力保留备用）
- 不引入 SSR / Next.js（pheromoneai 是 SPA 后台，Umi CSR 足够）
- 不引入 redux / mobx（TanStack Query + Umi model 已够）
