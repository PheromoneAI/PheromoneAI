# Web 前端开发指南

pheromoneai 管理后台前端，位于 `web/`，技术栈：Ant Design Pro V6 + Umi 4 (@umijs/max) + React 19 + TanStack Query v5 + TypeScript。

## 环境要求

- Node.js ≥ 20
- pnpm 9+（`packageManager: pnpm@9.15.0`）

## 本地启动

### 方式一：连真实后端（推荐）

后端 admin 进程跑在 `:8080`（见 `openspec/ARCHITECTURE.md` 路由归属表）。前端 dev server 通过 `config/proxy.ts` 把 `/api/*` 代理到 `http://localhost:8080`。

```bash
# 1. 启动后端 admin（需 PG + Redis）
make run-admin          # 或 go run ./cmd/admin

# 2. 启动前端
cd web
pnpm install            # 首次
pnpm dev                # http://localhost:8000
```

登录走 GitHub OIDC：访问 `/login` → 点「使用 GitHub 登录」→ 跳 `/api/auth/github/start` → 回调 `/auth/callback?token=<jwt>`。

### 方式二：纯前端 mock（无后端）

`web/mock/` 提供开发态 mock（`auth.ts` + `teams.ts`）。`max dev` 默认启用 mock，无需后端即可预览页面：

```bash
cd web
pnpm install
pnpm dev
```

mock 用户为平台 Admin（`is_platform_admin: true`），可访问 `/admin/teams`。

> 生产构建 `pnpm build` 默认不打 mock 目录（`.umirc.ts` 中 `mock.exclude`）。

## 常用命令

```bash
pnpm dev          # 开发服务器（含 mock + proxy）
pnpm build        # 生产构建（dist/）
pnpm typecheck    # tsc --noEmit（先 max setup 生成 .umi 类型）
pnpm lint         # eslint
pnpm test         # vitest run（单元 + 组件测试）
pnpm test:watch   # vitest watch
```

## 目录结构

```
web/
├── config/             # Umi 配置
│   ├── routes.ts       # 路由表
│   ├── theme.ts        # antd theme token（colorPrimary / borderRadius / 中文字体）
│   ├── defaultSettings.ts  # ProLayout 设置
│   └── proxy.ts        # dev 代理（/api/ → admin:8080）
├── mock/               # 开发态 mock（生产构建不打）
├── src/
│   ├── access.ts       # Umi access 权限函数
│   ├── app.tsx         # getInitialState / request 拦截器 / QueryClient / layout
│   ├── global.less     # 全局样式
│   ├── locales/zh-CN.ts  # 中文文案常量（v0.1 不引 i18n 库）
│   ├── pages/          # 页面
│   │   ├── Login/      # 登录（GitHub OIDC）
│   │   ├── AuthCallback.tsx  # OIDC 回调
│   │   ├── Onboarding.tsx    # 引导（创建/加入 Team）
│   │   ├── Teams/      # Team 列表
│   │   ├── teams/      # TeamDetail / TeamMembers / TeamModels / TeamSettings
│   │   └── admin/AdminTeams.tsx  # 平台 Admin 跨 Team
│   ├── components/     # 复用组件（team / agent / RoleTag / PageContainer）
│   ├── services/
│   │   ├── api/        # 服务端态 hooks（team / teamMember / teamModel / onboarding / admin / agent）
│   │   ├── request.ts  # 错误处理配置
│   │   └── typings.d.ts  # API 类型（对齐后端 DTO）
│   └── hooks/useSSE.ts  # SSE 流式（沙盒/eval，不走 Umi request）
└── .umirc.ts           # Umi 总配置
```

## 鉴权流程

1. **登录**：`/login` → GitHub OIDC → 后端签 JWT → 回调 `/auth/callback?token=<jwt>`
2. **持久化**：`AuthCallback` 调 `setJWT(token)` 写 `localStorage`（key `pheromoneai_jwt`）
3. **用户信息**：`app.tsx` 的 `getInitialState` 调 `GET /api/auth/me` 拿 `currentUser`
4. **请求注入**：`app.tsx` 的 `requestInterceptors` 自动给 `/api/*` 加 `Authorization: Bearer <jwt>`
5. **401**：`responseInterceptors` 清 JWT + 跳 `/login`
6. **onboarding**：`AuthCallback` 调 `/api/onboarding`，`has_team=false` → `/onboarding`，否则 `/teams`

> JWT 走 URL query 是 v0.1 权衡（内部使用 + HTTPS）。v0.2 计划改 httpOnly cookie。

## 服务端态约定

- **API 数据**用 TanStack Query（`useQuery` / `useMutation`），hooks 在 `src/services/api/{module}.ts`
- **客户端态**（user / theme）用 Umi `model`（`useModel('@@initialState')`）
- 写操作 `onSuccess` 调 `queryClient.invalidateQueries` 刷新列表
- **SSE 端点不走 `request`**，用 `src/hooks/useSSE.ts`（原生 EventSource + 手动注入 Auth 头）

## 设计审美约束

见 `openspec/project.md`「设计审美原则」：

- 不用紫色 / 渐变 / 全黑 dark mode
- `borderRadius: 6`（不用 12+）
- 优先系统中文字体（PingFang SC / Microsoft YaHei）
- 页面统一 `PageContainer` + `ProTable` / `ProForm`
- 关键属性带 tooltip；表单字段尽量有默认值；信息密度高（Table `size="middle"`）

## 测试

- vitest + @testing-library/react + jsdom
- `vitest.setup.ts` mock 了 `EventSource` 和 antd `message` 静态方法
- `@umijs/max` 在测试环境整体 mock（避免 esbuild 问题），见 `vitest.config.ts` 的 `server.deps.inline`
- 组件测试 mock `@umijs/max` 的 `history` 和 `@/app` 的 `getJWT`
