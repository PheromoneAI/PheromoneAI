# Tasks

## 1. 工程初始化

- [x] 1.1 在仓库根创建 `web/` 目录
- [x] 1.2 用 Ant Design Pro V6 脚手架初始化：
```bash
pnpm dlx create-umi@latest web --preset antd-pro
# 选择: TypeScript / Pro V6 / antd v6 / pnpm
```
- [x] 1.3 确认/调整 `package.json` 关键依赖版本：
  - `react@19.x`、`react-dom@19.x`
  - `antd@6.x`、`@ant-design/icons@5.x`、`@ant-design/pro-components@2.x`
  - `@umijs/max@4.x`（已 bundle Umi 核心）
  - `@tanstack/react-query@5.x`（新增，AntD Pro 不内置）
  - `dayjs@1.x`（替代 moment）
- [x] 1.4 添加 `.nvmrc` (Node 20 LTS)
- [x] 1.5 `pnpm install` 生成 `pnpm-lock.yaml` 提交版本控制

## 2. Umi 配置（`.umirc.ts` / `config/`）

- [x] 2.1 `config/config.ts` 总入口
- [x] 2.2 `config/defaultSettings.ts` 配置 ProLayout 默认设置：
  - `title: 'pheromoneai'`
  - `logo: '/logo.svg'`（占位）
  - `navTheme: 'light'`（避免过深显得 AI 味重）
  - `layout: 'mix'`（顶栏 + 侧栏，统一布局）
  - `splitMenus: false`
  - `colorPrimary: '#1677FF'`
  - `iconfontUrl: ''`（用本地 icons）
- [x] 2.3 `config/routes.ts`：定义路由表（占位，业务页由后续 proposal 添加）：
```typescript
export default [
  { path: '/login', component: 'Login', layout: false },
  {
    path: '/',
    layout: { /* ProLayout config */ },
    routes: [
      { path: '/', redirect: '/teams' },
      // 业务路由后续 proposal 增量添加
    ],
  },
  { path: '*', component: '404' },
];
```
- [x] 2.4 `config/proxy.ts`：开发代理后端 `/api`、`/share` 到 `:8001`
- [x] 2.5 `config/theme.ts`：自定义主题 token 覆盖（参考 design.md 配色规范）

## 3. 权限系统

- [x] 3.1 `src/access.ts`：定义所有权限点：
```typescript
export default function access(initialState: { currentUser?: API.CurrentUser }) {
  const { currentUser } = initialState ?? {};
  return {
    canPlatformAdmin: !!currentUser?.is_platform_admin,
    canEditTeam: (route: { teamRole?: string }) =>
      ['owner', 'admin'].includes(route.teamRole ?? ''),
    canEditAgent: (route: { agentRole?: string }) =>
      ['admin', 'write'].includes(route.agentRole ?? ''),
  };
}
```
- [x] 3.2 路由配置中通过 `access: 'canXxx'` 声明，未通过自动 403

## 4. 全局应用配置（`src/app.tsx`）

- [x] 4.1 `getInitialState`：启动时调 `GET /api/auth/me`，未登录跳 `/login`
- [x] 4.2 `layout`：注入 ProLayout 配置（侧边菜单、面包屑、用户头像下拉等）
- [x] 4.3 `request` 全局拦截器：
  - 请求时自动注入 `Authorization: Bearer <jwt>`
  - 响应 401 → 跳 `/login`
  - 响应 4xx/5xx → 通过 AntD message 提示（用 errorConfig + adaptor）

## 5. SSE Hook

- [x] 5.1 `src/hooks/useSSE.ts`：
```typescript
function useSSE<T = unknown>(
  url: string | null,
  options?: { onEvent?: (e: T) => void; enabled?: boolean }
): { events: T[]; status: 'idle'|'connecting'|'open'|'closed'|'error'; close: () => void }
```
- [x] 5.2 内部处理 EventSource + Last-Event-ID 自动重连 + unmount cleanup
- [x] 5.3 JWT 通过 query string 传递（EventSource 不支持自定义 Header）

## 6. TanStack Query 集成

- [x] 6.1 `src/app.tsx` 注入 QueryClientProvider
- [x] 6.2 默认配置：
```typescript
defaultOptions: {
  queries: {
    staleTime: 30_000,
    retry: 1,
    refetchOnWindowFocus: false,
  },
  mutations: { retry: 0 },
}
```
- [x] 6.3 错误统一通过 onError 调 message.error

## 7. 通用组件

- [x] 7.1 `src/components/AppMessageContext/`：AntD v5+ 推荐用法（已在 antd v6 提供更好的内置支持）
- [x] 7.2 `src/components/PageContainer/`：薄封装 ProPageContainer，统一页面标题样式
- [x] 7.3 `src/components/ErrorBoundary/`：React 错误边界
- [x] 7.4 `src/components/RoleTag/`：复用的角色标签（Owner/Admin/Member 三色）

## 8. 类型定义

- [x] 8.1 `src/services/typings.d.ts`：定义与后端对齐的 API 类型
```typescript
declare namespace API {
  type CurrentUser = {...};
  type Team = {...};
  type Agent = {...};
  type RunEvent = {...};
}
```
- [x] 8.2 后续 web proposal 在 `services/{module}/` 增加 typings + 请求函数

## 9. 主题与配色

- [x] 9.1 严格按 `design.md` 配色定义自定义主题 token：
  - Primary: `#1677FF`（蓝色操作）
  - Success: `#22C55E`
  - Warning: `#F59E0B`
  - Error: `#EF4444`
  - Background: `#F7F8FA`
  - Card: `#FFFFFF` border `#E5E7EB`
  - 字体 Inter / -apple-system / "PingFang SC" / "Microsoft YaHei"
- [x] 9.2 `src/global.less`：补 reset 样式 + 全局工具类

## 10. Mock 数据

- [x] 10.1 `mock/auth.ts`：Mock `/api/auth/me` 返回，开发时无后端也能跑前端
- [x] 10.2 后续 web proposal 增量加 Mock，CI 在 build 时禁用 Mock

## 11. Scripts 与 Make 集成

- [x] 11.1 `web/package.json` scripts:
  - `dev`: `umi dev`
  - `build`: `umi build`
  - `preview`: `umi preview`
  - `lint`: `eslint .`
  - `format`: `prettier --write src`
  - `typecheck`: `umi setup && tsc --noEmit`
- [x] 11.2 项目根 `Makefile` 增加 `web-install` / `web-build` / `web-lint` / `web-dev`

## 12. 测试

- [x] 12.1 引入 vitest + @testing-library/react
- [x] 12.2 `src/hooks/useSSE.test.ts`：mock EventSource
- [x] 12.3 `src/services/request.test.ts`：测试请求拦截器

## 13. 文档

- [x] 13.1 `web/README.md`：列出开发命令、AntD Pro 设计语言要点
- [x] 13.2 仓库 README 加 web 段
- [x] 13.3 `docs/design/16-frontend-architecture.md` 更新选型（v0.1 用 AntD Pro V6 + Umi）
