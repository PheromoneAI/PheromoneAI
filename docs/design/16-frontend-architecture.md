# D16. 前端架构

> 版本：v0.1.0  
> 日期：2026-06-28  
> 选型落地：`bootstrap-web-skeleton` change（AntD Pro V6 + Umi 4 + React 19）

## 16.1 技术栈

v0.1 采用蚂蚁集团 **Ant Design Pro V6** 作为前端基础框架（国内中后台事实标准），
开箱即用 Layout / 菜单 / 权限 / 面包屑 / Mock / 主题，业务页用 ProComponents 减少 90% 列表/表单代码。

| 项 | 选择 | 版本 |
|----|------|------|
| 框架 | React | 19.x |
| 应用框架 | Ant Design Pro V6 + Umi 4（`@umijs/max`） | V6 / 4.6.x |
| UI 组件 | antd | 6.x |
| 业务组件 | `@ant-design/pro-components`（ProLayout/ProTable/ProForm/ProDescriptions/ProCard） | 3.x（beta，唯一支持 antd v6 的线） |
| 图标 | `@ant-design/icons` | 6.x |
| 服务端态 | `@tanstack/react-query` | 5.x |
| 客户端态 | Umi model（`@umijs/max` 内置，轻量） | — |
| HTTP | Umi `request` 插件（基于 axios，自动 JWT 注入 + 401 跳转） | — |
| SSE | 自实现 `useSSE` Hook（EventSource 生命周期封装） | — |
| 语言 | TypeScript（strict + noUnusedLocals + noUncheckedIndexedAccess） | 5.6.x |
| 构建 | Umi 4（webpack 5 / utoo 双引擎，`esbuildMinifyIIFE`） | — |
| 包管理 | pnpm | 9+ |
| Node | LTS 20（`.nvmrc` 锁定） | 20 |
| 代码规范 | ESLint（`@umijs/lint`）+ Prettier | — |
| 测试 | Vitest + @testing-library/react | 4.x / 16.x |

### 选型说明

- **ProComponents 3.x（beta）**：稳定版 2.x 的 peer 是 `antd ^4 || ^5`，不支持 antd v6。
  3.x beta 的 peer 是 `antd ^6.0.0`，是 antd v6 + React 19 的唯一可用线。按「过时库用最新稳定版或平替」原则采用。
- **React 19 单副本**：umi 4.6.68 已合并 React 19 兼容（PR #13356）。
  pnpm 默认会因 `react-helmet-async@1.3.0` 的旧 peer（react ^18）拉出 React 18 副本，
  通过 `pnpm.overrides` + `peerDependencyRules.allowedVersions` 强制全树单 React 19 副本。
- **不引入**：redux/mobx（TanStack Query + Umi model 已够）、Tailwind（antd Token + Pro 已够）、
  Storybook（ProComponents 自带 demo）、i18n（v0.1 中文为主，能力保留）、SSR（SPA 后台足够）。

### 设计审美约束（见 `openspec/project.md`）

- 不用紫色 / 渐变 / 全黑 dark mode（避免 AI 味）
- `borderRadius=6`（不用 12+）
- 优先系统中文字体（PingFang SC / Microsoft YaHei）
- 页面统一 ProPageContainer + ProTable / ProForm / ProDescriptions
- 关键属性必有 tooltip，能有默认就默认，信息密度高（Table size="middle"）

## 16.2 路由设计

```
/login                    ← GitHub OIDC 登录跳转
/teams                    ← Team 列表
/teams/:tid               ← Team 下的 Agent 列表
/teams/:tid/members       ← Team 成员管理
/teams/:tid/models        ← Team 模型管理
/teams/:tid/agents/new    ← 创建 Agent
/agents/:name             ← Agent 详情
  ├── /config             ← 配置 (SOUL/模型/Skills/Tools/MCP)
  ├── /test               ← 沙盒测试 (内嵌聊天)
  ├── /channels           ← 渠道配置 (飞书/...)
  ├── /api                ← API 凭证管理
  ├── /logs               ← 调用日志
  ├── /eval               ← 评估面板
  └── /settings           ← 可见性/owners/删除
/agents/:name/chats/:tid  ← 历史聊天记录
```

## 16.3 核心组件

```
App
├── LoginPage
├── TeamList
├── TeamDetail
│   ├── AgentCard[]
│   ├── MemberList
│   └── ModelConfig
├── AgentDetail (Tab 切换)
│   ├── ConfigTab        ← SOUL/MCP/Skill/Tool 配置表单
│   ├── TestTab          ← 聊天窗口 + SSE 消费者
│   │   ├── ChatMessages  ← 消息列表 (含思考步骤/工具调用)
│   │   └── ChatInput     ← 输入框 + 发送按钮
│   ├── ChannelTab       ← 飞书/钉钉/企微 配置
│   ├── ApiTab           ← Token/AK:SK 管理 + curl 示例
│   ├── LogsTab          ← 调用记录列表
│   ├── EvalTab          ← 评估面板
│   └── SettingsTab      ← 可见性/owners/删除
└── ChatHistory          ← 历史会话
```

## 16.4 SSE 消费者

自实现 `useSSE` Hook（AntD Pro 无 SSE 方案）。封装 EventSource 生命周期：
connecting → open → closed/error，自动累积事件，unmount cleanup，JWT 走 query string。

```typescript
// web/src/hooks/useSSE.ts

function useSSE<T = unknown>(
  url: string | null,
  options?: { onEvent?: (e: T) => void; onError?: (e: Event) => void; enabled?: boolean },
): { events: T[]; status: 'idle'|'connecting'|'open'|'closed'|'error'; close: () => void }
```

- **Last-Event-ID 自动重连**：浏览器原生 EventSource 断线后自动重连并携带上次最后一条事件的 `id`
  （由后端在 SSE 响应里写入 `id:` 行），不手动管理。
- **JWT 传递**：EventSource 不支持自定义 Header，JWT 走 query string（`?token=<jwt>`），
  后端 SSE 端点允许这种方式（见 design.md）。
- **unmount cleanup**：组件卸载自动 `close()`，避免内存泄漏。

JWT 通过 query string 传递是 EventSource 的固有限制，gateway/admin 的 SSE 端点需支持 `?token=` 鉴权。

## 16.5 聊天消息格式

SSE 事件流中的消息类型：

```typescript
type RunEvent =
  | { type: 'token'; text: string }              // 打字机 token
  | { type: 'thinking'; text: string }            // 思考过程
  | { type: 'tool_call'; tool: string; input: any } // 工具调用
  | { type: 'tool_result'; tool: string; output: any } // 工具结果
  | { type: 'error'; message: string }            // 错误
  | { type: 'end'; usage: TokenUsage }            // 结束
```

## 16.6 状态管理

服务端态与客户端态分工（spec 强制）：

- **服务端 API 数据** → TanStack Query v5（`QueryClientProvider` 注入 root）
  - `staleTime: 30s` / `retry: 1` / `refetchOnWindowFocus: false` / `mutations.retry: 0`
  - 错误统一 `onError` → `message.error`
- **纯客户端 UI 态**（折叠面板、抽屉开关等）→ Umi model（`@umijs/max` 内置）
- **SHALL NOT** 在 Umi model 中同步服务端态

JWT 管理：`localStorage`（`getJWT` / `setJWT` 在 `src/app.tsx` 导出，request 拦截器 + useSSE 共用）。

## 16.7 项目结构

```
web/
├── .umirc.ts                  # Umi 总配置（插件开关 / 路由 / 代理 / 主题 / sourcemap）
├── config/
│   ├── config.ts              # （.umirc.ts 即总入口，config/ 放拆分配置）
│   ├── defaultSettings.ts     # ProLayout 默认设置（navTheme=light / layout=mix / siderWidth=220）
│   ├── routes.ts              # 路由表（占位，业务页后续 proposal 增量加）
│   ├── proxy.ts               # dev 代理 /api /share → admin:8080
│   └── theme.ts               # antdTheme（ConfigProvider）+ proLayoutToken（ProLayout 专属）
├── mock/
│   └── auth.ts                # Mock /api/auth/me（开发无后端可跑，build 禁用）
├── src/
│   ├── app.tsx                # getInitialState / layout / request 拦截器 / QueryClientProvider
│   ├── access.ts              # 权限点 canPlatformAdmin / canEditTeam / canEditAgent
│   ├── global.less            # reset + 工具类
│   ├── pages/                 # Login / Teams / 403 / 404（业务页后续 proposal 加）
│   ├── components/
│   │   ├── AppMessageContext/ # antd App 上下文（message/notification/modal）
│   │   ├── PageContainer/     # 薄封装 ProPageContainer
│   │   ├── ErrorBoundary/     # React 错误边界
│   │   └── RoleTag/           # Owner/Admin/Member 三色角色标签
│   ├── hooks/
│   │   └── useSSE.ts          # SSE 消费 Hook
│   └── services/
│       ├── request.ts         # errorConfig（errorThrower / errorHandler）
│       └── typings.d.ts       # API 命名空间类型（CurrentUser/Team/Agent/RunEvent）
├── package.json
├── tsconfig.json              # strict + noUnusedLocals + noUncheckedIndexedAccess + @/* 别名
├── vitest.config.ts           # vitest + jsdom
└── .nvmrc                     # Node 20 LTS
```
