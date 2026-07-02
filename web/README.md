# PheromoneAI Web

PheromoneAI 管理后台前端。基于 **Ant Design Pro V6 + Umi 4 + React 19 + TypeScript**。

## 技术栈

| 项 | 选择 |
|----|------|
| 框架 | React 19 + Umi 4（`@umijs/max`） |
| UI | antd v6 + `@ant-design/pro-components` v3 |
| 服务端态 | TanStack Query v5 |
| 客户端态 | Umi model（内置） |
| HTTP | Umi `request`（基于 axios，JWT 自动注入 + 401 跳转） |
| SSE | 自实现 `useSSE` Hook |
| 构建 | Umi 4（webpack 5，`esbuildMinifyIIFE` + sourcemap） |
| 测试 | Vitest + @testing-library/react |
| 包管理 | pnpm 9+ / Node 20 LTS |

> ProComponents 用 3.x beta：稳定版 2.x 的 peer 是 antd ^4||^5，不支持 antd v6。
> 3.x beta 的 peer 是 antd ^6，是 antd v6 + React 19 的唯一可用线。

## 开发命令

```bash
pnpm install          # 装依赖（首次）
pnpm dev              # 启动 dev server（默认 :8000，代理 /api /share → admin:8080）
pnpm build            # 生产构建 → dist/（含 sourcemap）
pnpm preview          # 预览构建产物
pnpm typecheck        # tsc --noEmit（max setup 生成类型后）
pnpm lint             # eslint
pnpm format           # prettier --write src
pnpm test             # vitest run
pnpm test:watch       # vitest watch
```

也可在仓库根用 Make：

```bash
make web-install web-dev web-build web-lint web-typecheck web-test
```

## 开发代理

`config/proxy.ts` 把 dev 请求代理到后端 admin（:8080）：

- `/api/*` → `http://localhost:8080`（B 端 JWT 域）
- `/share/*` → `http://localhost:8080`（评估报告分享，公开 + token）

> 路由归属见 `openspec/ARCHITECTURE.md`：前端只调 admin（:8080），不直接调 gateway（:8081）。

## AntD Pro 设计语言要点

遵循 `openspec/project.md`「设计审美原则」（少 AI 味、符合中国用户审美）：

- **配色**（`config/theme.ts`）：主色 `#1677FF`，Success `#22C55E`，Warning `#F59E0B`，Error `#EF4444`，背景 `#F5F7FA`
- **不用**紫色 / 渐变背景 / 全黑 dark mode / 过度圆角
- **borderRadius=6**（不用 12+）
- **字体**：系统中文字体优先（PingFang SC / Microsoft YaHei），不引入 Inter
- **布局**：ProLayout `navTheme=light` + `layout=mix`（顶栏 + 侧栏），`siderWidth=220`
- **页面统一**：ProPageContainer + ProTable / ProForm / ProDescriptions
- **信息密度高**：Table `size="middle"`
- **关键属性必有 tooltip**，能有默认就默认，能后置校验就后置

## 目录结构

```
src/
├── app.tsx          # getInitialState / layout / request 拦截器 / QueryClientProvider
├── access.ts        # 权限点
├── global.less      # reset + 工具类
├── pages/           # Login / Teams / 403 / 404
├── components/      # AppMessageContext / PageContainer / ErrorBoundary / RoleTag
├── hooks/useSSE.ts  # SSE 消费 Hook
└── services/        # request.ts (errorConfig) + typings.d.ts (API 类型)
```

业务页面（Team 列表、Agent 详情、评估面板等）由后续 web proposal 增量添加。
