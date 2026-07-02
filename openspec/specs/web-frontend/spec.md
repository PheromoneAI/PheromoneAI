# web-frontend Specification

## Purpose

pheromoneai Web 端：基于 **Ant Design Pro V6 + Umi 4 + React 19 + TypeScript** 构建。覆盖 Team 管理、Agent CRUD、沙盒测试、API 凭证、日志查看、评估面板、设置等所有 v0.1 范围内的 UI 能力。

设计原则：简洁专业、信息密度高、符合国内中后台审美（参考飞书、钉钉、阿里云）；少 AI 味（避免紫色 / 渐变 / 过度圆角）；页面布局统一（所有页用 ProPageContainer + ProTable / ProForm / ProDescriptions）；关键属性必有 tooltip 说明。

详细背景见 `docs/design/16-frontend-architecture.md` 和 `docs/requirements/03-evaluation.md § 3.5 / § 3.12`。
## Requirements
### Requirement: 技术栈

系统 SHALL 使用以下前端技术栈：

| 项 | 选择 |
|----|------|
| 框架 | React 19 |
| 语言 | TypeScript 5.6+ strict |
| 应用框架 | Umi 4（@umijs/max） |
| 构建工具 | utoo（Pro V6 集成，比 Vite 快 42%） / webpack 5 兼容 |
| UI 库 | Ant Design v6 |
| 业务组件 | @ant-design/pro-components（ProLayout / ProTable / ProForm / ProDescriptions / ProCard） |
| 路由 | Umi 内置（基于 React Router） |
| 服务端态 | TanStack Query v5 |
| 客户端态 | Umi `model`（@umijs/max 内置） |
| HTTP | Umi `request`（基于 axios） |
| SSE | 自实现 useSSE Hook + 原生 EventSource |
| 图表 | @ant-design/charts（评估面板用） |
| 代码编辑器 | Monaco Editor（SOUL 编辑器、JSON payload） |
| Markdown | react-markdown |
| 导出 | file-saver |
| 包管理 | pnpm 9+ |
| 代码规范 | ESLint v9 + Prettier |

#### Scenario: 严格 TypeScript

- **GIVEN** tsconfig
- **THEN** 启用 `strict: true`、`noUnusedLocals`、`noUnusedParameters`
- **AND** 避免 `any`，优先 `unknown` 或具体类型

#### Scenario: 包管理

- **WHEN** 安装依赖
- **THEN** 使用 `pnpm install`
- **AND** lockfile `pnpm-lock.yaml` 提交版本控制

---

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

### Requirement: SSE 消费组件

系统 SHALL 提供统一 `useSSE` Hook，封装 EventSource 连接、断线重连、事件状态管理。

#### Scenario: Hook 签名

- **GIVEN** `src/hooks/useSSE.ts`
- **THEN** 暴露：
```typescript
function useSSE<T = RunEvent>(
  url: string,
  options?: { onEvent?: (e: T) => void; onError?: (err: Error) => void }
): {
  events: T[];
  status: 'connecting' | 'open' | 'closed' | 'error';
  close: () => void;
};
```

#### Scenario: 自动重连

- **WHEN** 网络断开
- **THEN** EventSource 自动重连（浏览器默认行为）
- **AND** 自动在请求头携带 `Last-Event-ID`，让 Gateway 从 Redis Stream 回放

#### Scenario: 事件类型

- **WHEN** 用于 run 沙盒/外部 API 调用
- **THEN** 事件类型为：
```typescript
type RunEvent =
  | { type: 'token'; text: string }
  | { type: 'thinking'; text: string }
  | { type: 'tool_call'; tool: string; input: unknown }
  | { type: 'tool_result'; tool: string; output: unknown }
  | { type: 'interrupt'; tool: string; input: unknown }
  | { type: 'error'; message: string }
  | { type: 'end'; usage: TokenUsage };
```

#### Scenario: 评估进度事件

- **WHEN** 用于评估 run 进度订阅
- **THEN** 事件类型见 `eval-panel` spec 中的 SSE 推送约定

---

### Requirement: 状态管理

系统 SHALL 用 Zustand 管理客户端态、TanStack Query 管理服务端态。

#### Scenario: Auth Store

- **GIVEN** `src/store/useAuthStore.ts`
- **THEN** 暴露：
```typescript
interface AuthState {
  user: User | null;
  jwt: string | null;
  isPlatformAdmin: boolean;
  setAuth: (jwt: string) => void;
  logout: () => void;
}
```
- **AND** JWT 持久化到 localStorage，刷新页不丢失

#### Scenario: 服务端态走 TanStack Query

- **GIVEN** 所有 API 数据（Team 列表、Agent 详情、运行历史、配额）
- **THEN** 使用 `useQuery` / `useMutation`，自动缓存 + invalidate
- **AND** SHALL NOT 直接用 Zustand 存服务端数据

---

### Requirement: HTTP 客户端

系统 SHALL 提供统一 `apiClient`，自动注入 JWT、统一错误处理、401 自动跳登录。

#### Scenario: 自动注入 JWT

- **WHEN** 发起任何 `/api/*` 请求
- **THEN** 自动添加 `Authorization: Bearer <jwt>` 头（从 useAuthStore 取）

#### Scenario: 401 处理

- **WHEN** 任意 API 返回 401
- **THEN** 清除本地 JWT
- **AND** 重定向 `/login`

#### Scenario: 业务错误处理

- **WHEN** 返回 4xx/5xx 业务错误（含 `error` 和 `message` 字段）
- **THEN** 通过 AntD `message.error()` 展示
- **AND** 错误信息从 `AppMessageContext` 取实例，不用 `message.error` 静态方法

---

### Requirement: 登录与引导

系统 SHALL 实现 GitHub OIDC 登录流程，未加入 Team 的用户走引导页。

#### Scenario: 登录入口

- **WHEN** 访问 `/login`
- **THEN** 渲染"使用 GitHub 登录"按钮
- **AND** 点击后跳转后端 `/api/auth/github/start`

#### Scenario: 回调处理

- **WHEN** 浏览器到达 `/auth/callback?token=<jwt>`（后端回调后重定向）
- **THEN** 解析 query 中的 `token`，调用 `useAuthStore.setAuth(token)`
- **AND** 调 `GET /api/auth/me` 拉用户信息更新 store
- **AND** 重定向到 `/teams`

#### Scenario: 引导页

- **WHEN** `useQuery(['teams'])` 返回空数组
- **THEN** 渲染 `/onboarding`，提供「创建 Team」和「等待邀请」两个选项
- **AND** 「创建 Team」打开表单弹窗，提交后跳 `/teams/:tid`

---

### Requirement: Team 管理页

系统 SHALL 在 `/teams/:tid` 实现 Team 下 Agent 卡片列表 + 创建入口 + 成员/模型管理子页。

#### Scenario: Agent 列表卡片

- **WHEN** 进入 Team 页
- **THEN** 每个 Agent 渲染为卡片，含：
  - 名称 + 状态徽章（draft / published / disabled / archived）
  - 可见性（Private / Public）
  - 主要 owners
  - Skills/Tools/MCP 数量
  - 今日调用量 + 成功率
  - 渠道开关指示器
- **AND** 卡片右上角悬停显示「编辑 / 删除 / 复制」操作

#### Scenario: 过滤与搜索

- **WHEN** 列表上方提供过滤栏
- **THEN** 支持按状态、可见性筛选 + 关键字搜索（name + description）

#### Scenario: 成员管理

- **WHEN** 进入 `/teams/:tid/members`
- **THEN** Table 显示成员列表，列：用户名、角色（owner/admin/member）、加入时间、操作
- **AND** Team Owner 可添加/移除/改角色
- **AND** Team Admin 可添加/移除（不可改角色）

#### Scenario: 模型管理

- **WHEN** 进入 `/teams/:tid/models`
- **THEN** Table 显示当前模型池，列：名称、Provider、model_name、状态、操作
- **AND** Team Admin 以上可添加/编辑/禁用/删除
- **AND** API Key 仅创建时输入框可见，列表只显示 prefix（如 `sk-***xxxx`）

---

### Requirement: Agent 详情页 Tab 结构

系统 SHALL 在 `/agents/:name` 提供 6 个 Tab，按权限隐藏不可见 Tab。

#### Scenario: Tab 列表

- **GIVEN** Agent 详情页
- **THEN** Tab 顺序：「配置」「测试」「API」「日志」「评估」「设置」
- **AND** 「测试」需要 Agent Write 以上，否则隐藏
- **AND** 「API」「设置」需要 Agent Admin / Team Owner，否则隐藏

#### Scenario: 默认 Tab

- **WHEN** 进入详情页未指定 Tab
- **THEN** 默认显示「配置」

#### Scenario: Tab URL 同步

- **WHEN** 切换 Tab
- **THEN** URL 同步到 `/agents/:name/{tab}`
- **AND** 刷新页面后保持当前 Tab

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

### Requirement: 测试 Tab（沙盒）

系统 SHALL 在测试 Tab 内嵌聊天窗口，调 `/sandbox/runs/stream` 端点，与生产隔离。

#### Scenario: 聊天窗口组件

- **GIVEN** 测试 Tab
- **THEN** 组件含：
  - 消息列表（用户/助手/思考/工具调用区分样式）
  - 输入框 + 发送按钮
  - 「重置」按钮（新建 thread）
  - 「查看 State」按钮（展开 eino state 调试用）
  - 顶部显示 Token 消耗 + 延迟

#### Scenario: SSE 流式渲染

- **WHEN** 用户发送消息
- **THEN** 调 `POST /api/agents/:name/sandbox/runs/stream`
- **AND** 通过 `useSSE` 消费事件，按 token 渐进渲染
- **AND** 工具调用以折叠卡片展示（点击展开输入/输出）
- **AND** 思考过程以灰色斜体展示

#### Scenario: 不消耗配额提示

- **WHEN** 测试 Tab 进入
- **THEN** 顶部显示「沙盒测试不消耗 Agent API 配额」提示条

---

### Requirement: API Tab

系统 SHALL 在 API Tab 提供 Bearer Token 列表 + AK/SK 查看与重置 + curl 示例。

#### Scenario: Bearer Token 列表

- **WHEN** Agent Admin 进入 API Tab
- **THEN** Table 列出已有 Token，列：name、token_prefix、scopes、created_at、last_used_at、expires_at、操作
- **AND** 「创建 Token」按钮打开弹窗，提交后弹窗顶部显示完整 token（一次性，附「我已复制」确认）

#### Scenario: AK/SK 操作

- **WHEN** Agent Admin 进入 AK/SK 区域
- **THEN** 显示 access_key 全文 + 「查看 SK」按钮 + 「重置 AK/SK」按钮
- **AND** 「查看 SK」点击后弹出二次验证对话框（输入密码或最近 OIDC 刷新）
- **AND** 「重置」需要二次确认 + 显示新 SK 一次

#### Scenario: curl 示例

- **WHEN** 用户点击「示例」
- **THEN** 提供 Bearer 和 HMAC 两套 curl 命令模板，AK/SK 占位符填入实际值
- **AND** 提供「复制」按钮

---

### Requirement: 日志 Tab

系统 SHALL 在日志 Tab 展示 run 调用历史，支持过滤和详情查看。

#### Scenario: 列表展示

- **WHEN** Agent Read 以上进入日志 Tab
- **THEN** Table 列：时间、run_id、source（web/api/feishu/a2a）、status、duration、total_tokens、caller、操作
- **AND** 默认显示最近 7 天，按时间倒序

#### Scenario: 过滤

- **GIVEN** Table 上方过滤栏
- **THEN** 支持：时间范围、status、source、event_type（如 `quota_warn`）

#### Scenario: 详情抽屉

- **WHEN** 点击某行
- **THEN** 右侧抽屉展示该 run 完整事件流（含 token 序列、tool calls、最终输出）
- **AND** 提供「重放」按钮（仅 sandbox 模式可用，沙盒测试 Tab 中复现）

---

### Requirement: 评估 Tab

系统 SHALL 在评估 Tab 提供场景列表 + 编辑器 + 运行详情 + 对比视图，UI 风格对标 Dify / LangSmith。

详细 UI 设计见 `docs/requirements/03-evaluation.md § 3.5 / § 3.12`。

#### Scenario: 场景列表页

- **WHEN** 进入 `/agents/:name/eval`
- **THEN** 左右两栏布局：
  - 左侧场景卡片列表（含运行历史摘要）
  - 右侧选中场景的运行历史 + 7 天质量趋势 sparkline

#### Scenario: 场景编辑器

- **WHEN** 点击「编辑场景」进入 `/agents/:name/eval/scenarios/:sid`
- **THEN** 上方两栏布局：基本信息 + Agent 配置快照
- **AND** 下方步骤定义区，每步可：
  - 选择类型（用户消息 / 注入外部事件）
  - 编辑消息模板（含 `{{var}}` 占位符）
  - 添加断言（弹窗选择类型 + 阈值）
- **AND** 变量集表格（Add 行，每行对应一个测试用例）

#### Scenario: 运行详情 Dashboard

- **WHEN** 进入 `/agents/:name/eval/runs/:rid`
- **THEN** 顶部摘要卡片：状态、通过率、Token、耗时
- **AND** 中部按测试用例展开时间线视图
- **AND** 下方可视化分析（工具调用轨迹、Token 分布箱线图、LLM Judge 分数条形图）
- **AND** 支持 SSE 实时进度（运行中）

#### Scenario: 对比视图

- **WHEN** 进入 `/agents/:name/eval/compare?runs=A,B`
- **THEN** 上方关键指标 Diff 表格 + 通过率可视化进度条
- **AND** 逐用例 Diff（失败标红）
- **AND** 底部「切换建议」文本（基于通过率/Token/延迟自动生成）

#### Scenario: 模板市场

- **WHEN** 在场景列表点击「从模板创建」
- **THEN** 弹出模板市场页面（卡片式 + 搜索 + 分类）
- **AND** 点击「使用此模板」打开新场景编辑器，默认填充模板内容

---

### Requirement: 设置 Tab

系统 SHALL 在设置 Tab 提供可见性切换、配额管理、Agent 删除等操作。

#### Scenario: 可见性切换

- **WHEN** Agent Admin 切换 visibility 单选框（Private/Public）
- **THEN** 调 `PATCH /api/agents/:name` 更新
- **AND** 若改为 Public，附加二次确认（「该 Agent 将对全平台可见」）

#### Scenario: 配额管理

- **GIVEN** 「使用配额」卡片
- **THEN** 表单字段：启用开关、soft_limit 开关、Token 总量+窗口、每用户每日/小时、RPM
- **AND** 「查看使用统计」按钮跳到 quota/usage 详情

#### Scenario: 危险操作区

- **GIVEN** 页面底部「危险操作」区
- **THEN** 提供：
  - 「停用 Agent」按钮（published → disabled）
  - 「归档 Agent」按钮（→ archived）
  - 「删除 Agent」按钮（软删除 + 二次确认，需输入 Agent name 确认）

---

### Requirement: 主题与风格

系统 SHALL 采用 Dify 风格的克制设计，统一配色和间距规范。

#### Scenario: 配色

- **GIVEN** 全局主题
- **THEN** 主色：
  - Background: `#F7F8FA`
  - Card: `#FFFFFF` + 1px border `#E5E7EB`
  - Primary: `#1677FF`
  - Success/Pass: `#22C55E`
  - Danger/Fail: `#EF4444`
  - Warning: `#F59E0B`
  - Text Primary: `#1F2937`
  - Text Secondary: `#6B7280`

#### Scenario: 字体与间距

- **GIVEN** 全局样式
- **THEN** 字体：Inter / system-ui，14px 正文 / 12px 辅助
- **AND** 圆角：8px 卡片，6px 按钮，4px 标签
- **AND** 阴影：`0 1px 3px rgba(0,0,0,0.06)`
- **AND** 组件间距 16px，区块间距 24px

---

### Requirement: 移动端适配

系统 SHALL 在窄屏（<768px）保证基础可用，但不强求所有功能完美适配（主要场景是桌面）。

#### Scenario: 列表布局

- **WHEN** 屏幕宽度 < 768px
- **THEN** Agent 卡片 grid 切换为单列堆叠
- **AND** 表格切换为卡片列表（每行 = 一张卡片）

#### Scenario: 编辑器单栏

- **WHEN** 屏幕宽度 < 1024px
- **THEN** 评估场景编辑器隐藏 Agent 配置快照侧栏
- **AND** SOUL.md 编辑器折叠预览面板

---

### Requirement: 项目结构

系统 SHALL 按以下目录组织前端代码：

```
web/
├── src/
│   ├── main.tsx               # 入口
│   ├── App.tsx                # 路由配置
│   ├── pages/                 # 页面级组件（按路由）
│   │   ├── LoginPage.tsx
│   │   ├── OnboardingPage.tsx
│   │   ├── TeamListPage.tsx
│   │   ├── TeamDetailPage.tsx
│   │   ├── AgentDetailPage.tsx
│   │   ├── eval/...
│   │   └── admin/...
│   ├── components/            # 业务组件
│   │   ├── chat/
│   │   ├── agent/
│   │   ├── eval/
│   │   └── ui/                # 通用 UI 封装
│   ├── hooks/
│   │   ├── useSSE.ts
│   │   ├── useAuth.ts
│   │   └── ...
│   ├── store/
│   │   ├── useAuthStore.ts
│   │   └── ...
│   ├── api/
│   │   ├── client.ts          # fetch 封装
│   │   └── endpoints/         # 各模块 API 客户端
│   ├── types/                 # TypeScript 类型
│   └── styles/
├── package.json
├── pnpm-lock.yaml
├── tsconfig.json
└── vite.config.ts
```

#### Scenario: 组件文件命名

- **WHEN** 创建 React 组件文件
- **THEN** PascalCase（如 `UserProfile.tsx`）
- **AND** 非组件文件用 kebab-case（如 `auth-service.ts`）

#### Scenario: ESLint 与 Prettier

- **GIVEN** 配置文件
- **THEN** `.prettierrc.json` 设置：4 空格缩进、100 字符行宽、单引号、JSX 双引号、末尾分号
- **AND** ESLint 启用 TypeScript ESLint 推荐规则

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

系统 SHALL 在 Login 页提供用户名密码（主）与 GitHub OIDC（次）两种登录入口，回调页解析 token 后按 onboarding 状态跳转。登录页采用 Apple 浅色风格，修复左右滚动条，删除开发态 JWT 直填。

#### Scenario: Login 入口（Apple 浅色风格）

- **WHEN** 访问 `/login`
- **THEN** 渲染浅灰渐变背景 + 白色细边框大圆角卡片（宽度 380px，box-sizing border-box）
- **AND** 卡片含极简 logo + 标题"登录到 PheromoneAI" + 用户名/密码输入框 + 胶囊主按钮"登录"
- **AND** 主按钮点击 → POST `/api/auth/login` `{username, password}`
  - 成功 → 走与 OIDC 回调相同的 setJWT + /api/auth/me + onboarding 跳转路径
  - 401 → 显示"用户名或密码错误"
- **AND** 卡片下方"或使用以下方式"分隔 + GitHub 圆形按钮（44px 圆，白底细边框），点击 → `window.location.href = '/api/auth/github/start'`

#### Scenario: 删除开发态

- **WHEN** 渲染 Login 页
- **THEN** SHALL NOT 渲染 devHint Alert（消除 antd `message` 弃用警告）
- **AND** SHALL NOT 渲染 JWT 直填表单或任何"开发者入口"（已有密码登录）

#### Scenario: 无左右滚动条

- **WHEN** 渲染 Login 页
- **THEN** 登录按钮区域 SHALL NOT 出现左右滚动条
- **AND** 卡片固定宽度 + `global.less` 全局 `html,body{overflow-x:hidden}` 兜底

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

### Requirement: AgentDetail Tab 结构

系统 SHALL 在 `/agents/:name` 提供 6 个 Tab，按 RBAC 隐藏不可见项，Tab URL 与路由同步，刷新保留当前 Tab。

#### Scenario: Tab 列表

- **GIVEN** Agent 详情页
- **THEN** Tab 顺序：配置 / 测试 / API / 日志 / 评估 / 设置
- **AND** 默认 Tab = 配置

#### Scenario: 权限隐藏

- **WHEN** 当前用户 Agent role = read 或 Team Member
- **THEN** 不渲染 测试 / API / 设置 Tab

#### Scenario: 直接访问无权限 Tab

- **WHEN** URL = `/agents/{name}/api` 但用户非 Admin
- **THEN** 自动 redirect 到第一个有权限的 Tab（默认 config）

#### Scenario: Tab URL 同步

- **WHEN** 切换 Tab
- **THEN** URL 同步 `/agents/{name}/{tab}`
- **AND** 浏览器刷新后 ProTabs activeKey 从 URL 解析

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

### Requirement: SoulEditor 双栏组件

系统 SHALL 提供 `SoulEditor` 组件，左 Monaco markdown 编辑器、右 react-markdown 预览，宽屏双栏 / 窄屏 Tab 切换。

#### Scenario: 双栏渲染

- **WHEN** 屏幕宽度 >= 1280px
- **THEN** 左右各占 50%
- **AND** 左 Monaco language=markdown，右 react-markdown 同步渲染

#### Scenario: 窄屏单栏

- **WHEN** 屏幕宽度 < 1280px
- **THEN** 默认隐藏预览
- **AND** 顶部「预览」按钮切换 Tab

#### Scenario: 工具栏

- **WHEN** 渲染编辑器
- **THEN** 顶部含「插入模板」下拉、字数统计、Fullscreen 按钮

### Requirement: TestTab 沙盒聊天

系统 SHALL 在 TestTab 实现内嵌聊天窗口，使用 useSSE Hook 连接 `/api/agents/{name}/sandbox/runs/stream`，实时流式渲染 token / thinking / tool_call / tool_result。

#### Scenario: 顶部 Banner

- **WHEN** 进入 TestTab
- **THEN** 顶部展示 Banner: 「沙盒测试不消耗 Agent API 配额，不写入用户记忆」
- **AND** 颜色 type=info（蓝色）

#### Scenario: ChatWindow 主体

- **GIVEN** ChatWindow 组件
- **THEN** 包含：
  - 消息列表（按 thread_id 分组）
  - 输入框 + 发送按钮（Enter 发送 / Shift+Enter 换行）
  - 「重置」按钮（新 thread_id）
  - 顶部统计：Token 消耗 + 平均延迟

#### Scenario: 流式渲染

- **WHEN** 用户发送消息
- **THEN** POST `/api/agents/{name}/sandbox/runs/stream?token=<jwt>`
- **AND** EventSource 接收事件流
- **AND** token 事件渐进追加到当前 assistant 气泡
- **AND** thinking 事件以灰色斜体展示
- **AND** tool_call / tool_result 折叠卡片展示

#### Scenario: 完成态

- **WHEN** 收到 end 事件
- **THEN** SSE 连接关闭
- **AND** 输入框可用，允许下一轮

#### Scenario: 取消运行

- **WHEN** receiving 状态用户点击「停止」
- **THEN** 调 POST `/api/threads/{tid}/runs/{rid}/cancel`
- **AND** 收到 cancelled end 事件后清理状态

### Requirement: useSSE Hook 实现

系统 SHALL 提供 `useSSE` 通用 Hook，封装 EventSource、自动重连、Last-Event-ID 续传、JWT 通过 query 传递。

#### Scenario: Hook 签名

- **GIVEN** `src/hooks/useSSE.ts`
- **THEN** 导出：
```typescript
useSSE<T>(url: string, options?: { onEvent?, onError?, lastEventId? }):
  { events: T[]; status: 'connecting'|'open'|'closed'|'error'; close: () => void }
```

#### Scenario: JWT 通过 query

- **WHEN** url 拼接 `?token={jwt}`
- **THEN** EventSource 直接打开（浏览器限制无法注入 header）
- **AND** 后端 add-gateway-sse-and-sandbox 接受 query token 兜底

#### Scenario: 自动重连

- **WHEN** 网络中断
- **THEN** EventSource 默认行为自动重连
- **AND** 重连请求自动携带 `Last-Event-ID`

#### Scenario: 410 处理

- **WHEN** SSE 重连返回 410（lastEventID 过期）
- **THEN** events 数组保留，status='closed'
- **AND** 调用方决定是否 fallback REST 查最终结果

### Requirement: ApiTab 凭证管理

系统 SHALL 在 ApiTab 提供 Bearer Token / AK / SK / curl 示例 4 个区块，凭证一次性展示，二次验证查看 SK。

#### Scenario: Bearer Token 列表

- **WHEN** Agent Admin 进入 ApiTab
- **THEN** ProTable 列：name、token_prefix、scopes、created_at、last_used_at、expires_at、操作
- **AND** 顶部「创建 Token」按钮 → ModalForm

#### Scenario: Token 一次性展示

- **WHEN** 创建 Token 成功
- **THEN** Modal 大字号粗体显示完整 token
- **AND** 「我已复制」复选框未勾选时「关闭」按钮 disabled
- **AND** 关闭后无法再次查看

#### Scenario: SK 二次验证查看

- **WHEN** Agent Admin 点击「查看 SK」
- **THEN** 弹窗：「请重新认证以查看密钥」+ 「重新登录」按钮
- **AND** 用户走 OIDC `prompt=login` 流程
- **AND** 回调后调 POST `/api/auth/verification-token` 获取短 token
- **AND** 调 POST `/api/agents/{name}/access-key/reveal` body `{verification_token}`
- **AND** 显示 SK Modal（一次性）

#### Scenario: 重置 AK/SK

- **WHEN** Agent Admin 点击「重置 AK/SK」
- **THEN** 弹窗二次确认（输入 Agent name）
- **AND** 调 POST `/access-key/reset`
- **AND** 显示新 SK Modal（一次性）

#### Scenario: curl 示例

- **GIVEN** ApiTab 底部「调用示例」
- **THEN** Tab 切换 Bearer / HMAC
- **AND** 模板自动填充实际 AK，SK 显示 `***xxxx`（用户复制后自行替换）
- **AND** 提供「复制完整命令」按钮

### Requirement: LogsTab 列表与详情

系统 SHALL 在 LogsTab 用 ProTable 展示 run 调用历史，详情通过 RunDetailDrawer 抽屉展示完整事件流。

#### Scenario: 列定义

- **WHEN** 渲染 ProTable
- **THEN** 列：created_at、run_id (复制按钮)、source、status、duration_ms、total_tokens、caller、操作

#### Scenario: 过滤

- **GIVEN** 顶部 ProForm
- **THEN** 支持过滤：时间范围、status、source、event_type=quota_warn

#### Scenario: 默认显示

- **WHEN** 进入 LogsTab 无过滤
- **THEN** 默认最近 7 天，倒序

#### Scenario: 详情抽屉

- **WHEN** 点击行
- **THEN** 右侧抽屉展开 RunDetailDrawer
- **AND** 三 Tab：事件流 / 最终输出 / Metadata
- **AND** 事件流按 seq 渲染，thinking / tool_call 默认折叠
- **AND** 底部「复制到沙盒」按钮（把 input 传给 TestTab）

### Requirement: SettingsTab 危险操作

系统 SHALL 在 SettingsTab 提供可见性 / 配额 / fallback / 危险操作 4 个区块，删除操作要求二次输入 Agent name 确认。

#### Scenario: 可见性切换

- **WHEN** Agent Admin 切换 visibility radio
- **AND** 改为 Public
- **THEN** 弹出二次确认（"该 Agent 将对全平台可见"）
- **AND** 确认后调 PATCH visibility

#### Scenario: 配额管理

- **GIVEN** 「使用配额」区块
- **THEN** 启用 Switch + soft_limit Switch + 4 个 InputNumber
- **AND** 「查看使用统计」按钮链接 `/agents/{name}/quota/usage`

#### Scenario: 删除二次确认

- **WHEN** 点击「删除 Agent」
- **THEN** Modal 要求输入 Agent name 字符串完全匹配
- **AND** 匹配通过后才启用「确认删除」按钮
- **AND** 调 DELETE `/api/agents/{name}`

### Requirement: EvalTab 占位

系统 SHALL 在 EvalTab 渲染 Empty 占位 + 「打开评估面板」按钮，真实评估 UI 由 `add-web-eval-panel` 接管。

#### Scenario: 占位渲染

- **WHEN** 进入 EvalTab
- **THEN** 渲染 AntD Empty 组件 + 描述「评估面板可帮助你回归测试 Agent 质量」
- **AND** 「打开评估面板」按钮链接 `/agents/{name}/eval/scenarios`

#### Scenario: 替换契约

- **GIVEN** add-web-eval-panel 部署后
- **WHEN** 用户进入 EvalTab
- **THEN** 占位 Empty 被替换为真实评估场景列表
- **AND** URL 不变

### Requirement: Monaco Editor 集成

系统 SHALL 集成 `@monaco-editor/react`，SOUL 编辑用 markdown 语法，extra_config 编辑用 JSON 语法，固定 vs-light 主题。

#### Scenario: 语言切换

- **WHEN** SoulEditor
- **THEN** Monaco language=markdown

- **WHEN** extra_config 编辑器
- **THEN** Monaco language=json + 启用 jsonSchema 校验

#### Scenario: 主题

- **WHEN** Monaco 渲染
- **THEN** theme="vs-light"
- **AND** v0.1 不启用 vs-dark（符合 spec 浅色默认）

#### Scenario: 懒加载

- **WHEN** App 启动
- **THEN** Monaco 通过 React.lazy 仅在 ConfigTab 加载
- **AND** 首屏 JS 体积不增加

### Requirement: 数据预取与缓存

系统 SHALL 用 TanStack Query 缓存 Agent 详情数据，多 Tab 切换不重复 fetch，写操作后 invalidate。

#### Scenario: 缓存 staleTime

- **WHEN** useAgent(name) 调用
- **THEN** queryKey = ['agent', name]
- **AND** staleTime = 60s（Tab 切换 60s 内不重新 fetch）

#### Scenario: 写操作 invalidate

- **WHEN** useUpdateAgent / usePublishAgent onSuccess
- **THEN** queryClient.invalidateQueries(['agent', name])
- **AND** 同时 invalidate `['runs', name]`（若改 status 后日志可能变化）

### Requirement: EvalTab 替换为 Redirect

系统 SHALL 在 `add-web-eval-panel` 部署后将 `add-web-agent-detail-tabs` 中的 EvalTab 占位替换为 redirect 到 `/agents/{name}/eval/scenarios`。

#### Scenario: 自动跳转

- **WHEN** 用户进入 `/agents/{name}/eval`
- **THEN** useEffect redirect 到 `/agents/{name}/eval/scenarios`
- **AND** 浏览器历史栈用 replace 不留 `/eval` 这一层

### Requirement: 场景列表左右两栏

系统 SHALL 在 `/agents/:name/eval/scenarios` 用左右两栏布局：左侧场景卡片列表，右侧选中场景的运行历史 + 7 天通过率 sparkline。

#### Scenario: 布局结构

- **GIVEN** ScenarioList 页
- **THEN** ProPageContainer 内 Row 8/16：
  - 左 8/24：ProList 场景卡片 + 顶部「新建」「从模板创建」按钮
  - 右 16/24：选中场景的运行历史 ProTable + Tiny Line sparkline

#### Scenario: 未选中态

- **WHEN** 用户未选择任何场景
- **THEN** 右侧 Empty 展示「请选择一个评估场景查看运行历史」

#### Scenario: 选中场景

- **WHEN** 用户点击左侧场景卡片
- **THEN** 右侧加载该场景的运行历史（最多 20 条）
- **AND** 顶部 sparkline 展示最近 7 天通过率趋势

#### Scenario: ScenarioCard 字段

- **WHEN** 渲染场景卡片
- **THEN** 含：name、description（截断）、最近运行通过率 Tag、用例数 + 步骤数、操作下拉

### Requirement: 场景编辑器左右分栏

系统 SHALL 在 ScenarioEditor 用左右分栏布局：左侧 Agent 配置快照（只读），右侧场景编辑表单。

#### Scenario: 配置快照

- **GIVEN** 左侧 ProDescriptions
- **THEN** 展示当前 Agent：
  - model 显示名
  - tool_groups / skills / mcp_servers 数量
  - SOUL.md 预览（前 500 字)
- **AND** 配置变更后场景断言阈值可能需要调整（提示信息）

#### Scenario: 编辑表单结构

- **GIVEN** 右侧表单
- **THEN** 分组：
  - 基本信息（name、description、template_id 只读）
  - eval_config（parallel_test_cases InputNumber 等）
  - 步骤区（StepEditor 数组）
  - 变量集（VarSetTable）

#### Scenario: 步骤动态列提取

- **WHEN** steps 中 user_message 含 `{{var}}` 占位符
- **THEN** VarSetTable 自动提取所有变量名作为列定义
- **AND** 添加新行时所有列必填

### Requirement: StepEditor 类型切换

系统 SHALL 在 StepEditor 提供两种步骤类型：用户消息 与 注入外部事件，对应不同字段。

#### Scenario: 用户消息

- **WHEN** 选择「用户消息」
- **THEN** 显示 Monaco markdown 编辑器（user_message）
- **AND** 占位符提示 `{{var_name}}` Tooltip 解释

#### Scenario: 外部事件注入

- **WHEN** 选择「注入外部事件」
- **THEN** 显示 ProForm 字段：tool_call_id, tool_name, server, result_body (Monaco JSON)
- **AND** 不显示 user_message

#### Scenario: 添加断言

- **WHEN** 点击「添加断言」
- **THEN** 弹出 AssertionEditor 弹窗
- **AND** 提交后断言添加到当前步骤的 assertions 数组

### Requirement: AssertionEditor 类型驱动

系统 SHALL 在 AssertionEditor 根据选择的断言 type 动态渲染对应配置字段（17 种断言类型）。

#### Scenario: type 切换

- **WHEN** 用户选择 type=tool_called
- **THEN** 渲染 ProFormSelect (tool name)

- **WHEN** 切换为 type=text_contains
- **THEN** 渲染 ProFormList (字符串数组)

- **WHEN** 切换为 type=llm_judge
- **THEN** 渲染 ProFormText (criteria) + ProFormDigit (threshold 0-1)

#### Scenario: 字段持久化

- **WHEN** 用户切换类型后再切回
- **THEN** 之前填写的字段值保留（局部 state）

### Requirement: RunDetail Dashboard

系统 SHALL 在 RunDetail 提供顶部摘要 + 时间线 + 可视化图表三层布局，运行中实时更新。

#### Scenario: 顶部摘要

- **GIVEN** RunDetail
- **THEN** StatisticCard 行展示：
  - 状态（pending/running/success/failed/cancelled）
  - 通过率（环形 Progress 百分比）
  - Total Tokens
  - 总耗时
  - 按钮组：取消（running 时） / 分享 / 导出下拉

#### Scenario: RunProgressTimeline

- **GIVEN** 中部时间线
- **THEN** 按 test_case 索引 Collapse 展开
- **AND** 内部按 step 顺序：
  - 用户消息（蓝色气泡）
  - Assistant 回复（白色气泡）
  - 工具调用折叠卡片
  - 断言结果（pass=绿 ✓ / fail=红 ✗ / error=橙 ⚠）

#### Scenario: 可视化图表

- **GIVEN** 下方图表区
- **THEN** 三个图表：
  - ToolCallChart：工具调用次数柱状图（@ant-design/plots Column）
  - TokenDistribution：Token 分布箱线图（Box）
  - JudgeScoreBar：LLM Judge 分数条形图（Bar）

#### Scenario: 实时进度

- **WHEN** run.status ∈ {pending, running}
- **THEN** useEvalProgress Hook 订阅 SSE
- **AND** 收到 progress 事件实时更新 UI
- **AND** 收到 completed 事件后停止订阅，refetch run

### Requirement: Compare 视图

系统 SHALL 在 Compare 页提供 Diff 表 + 通过率可视化 + 按用例对齐 + 切换建议，对比两次评估运行。

#### Scenario: URL 参数

- **WHEN** 访问 `/agents/{name}/eval/compare?runs=A,B`
- **THEN** 自动调 POST `/api/agents/{name}/eval/compare` body `{run_id_a:A, run_id_b:B}`
- **AND** 拿到 comparison_id 后 GET 详情

#### Scenario: Diff 表

- **GIVEN** 顶部 DiffTable
- **THEN** 列：指标、A 值、B 值、Diff、Diff %
- **AND** Diff 显示方向箭头：
  - pass_rate 上升=绿 ↑ / 下降=红 ↓
  - tokens / duration 下降=绿 / 上升=红

#### Scenario: 通过率进度条

- **GIVEN** Diff 表下方
- **THEN** A vs B 并排进度条 + 文字标签

#### Scenario: 用例对齐

- **WHEN** 中部按 test_case index 渲染
- **THEN** 左右各一列展示 A / B 的步骤结果
- **AND** 失败步骤标红
- **AND** 缺失（A 有 B 无 或相反）标灰

#### Scenario: 切换建议 Alert

- **GIVEN** 底部 Alert
- **THEN** type 与文字按 suggestion 字段：
  - recommended_to_switch → type=success，文字「B 优于 A，建议切换」
  - neutral → type=info，"基本持平"
  - not_recommended → type=warning，"通过率下降明显，不建议切换"

### Requirement: Templates 模板市场

系统 SHALL 在 `/agents/:name/eval/templates` 提供模板浏览页，按 source（builtin / organization / mine）分类，支持搜索。

#### Scenario: 分类 Tab

- **GIVEN** Templates 页
- **THEN** Tabs：builtin / organization / mine
- **AND** 顶部搜索框（按 name + description 模糊匹配）

#### Scenario: 模板卡片

- **WHEN** 渲染 ProList 卡片
- **THEN** 每个模板含：name、description、category 标签、author
- **AND** 操作：「使用此模板」按钮

#### Scenario: 使用模板

- **WHEN** 点击「使用此模板」
- **THEN** 弹出 Modal 选目标 Agent（默认当前 Agent）+ 新场景 name
- **AND** 调 POST `/api/eval/templates/{tid}/use`
- **AND** 成功后跳新场景编辑器 `/agents/{name}/eval/scenarios/{new_sid}`

### Requirement: 分享报告页

系统 SHALL 在 `/share/eval/:token` 提供独立路由的只读评估报告页，不渲染 ProLayout，支持密码保护。

#### Scenario: 路由独立

- **WHEN** 路径 `/share/eval/:token`
- **THEN** routes 配置 `layout: false`
- **AND** SHALL NOT 渲染 Pro Layout / 菜单 / 用户头像

#### Scenario: 拉取报告

- **WHEN** 页面加载
- **THEN** GET `/share/eval/{token}`
- **AND** 返回 200 → 渲染只读 RunDetail Dashboard

#### Scenario: 401 弹密码框

- **WHEN** 后端返回 401 share_password_required
- **THEN** 弹出密码 Modal
- **AND** 用户提交后带 `X-Share-Password` header 重试

#### Scenario: 410 过期

- **WHEN** 后端返回 410 share_token_expired
- **THEN** 渲染过期页：「评估报告已过期，请联系分享者重新生成」
- **AND** 提供「访问 pheromoneai」按钮跳主页

#### Scenario: 顶部 Banner

- **WHEN** 报告加载成功
- **THEN** 顶部 Banner：「这是只读评估报告 · 由 pheromoneai 生成 · {expires_at} 过期」

### Requirement: 分享 Modal

系统 SHALL 在 RunDetail 顶部「分享」按钮触发 Modal，生成分享链接后一次性展示。

#### Scenario: Modal 字段

- **WHEN** 点击「分享」
- **THEN** 弹出 Modal：
  - 「需要密码？」Switch
  - 密码输入框（Switch=true 时启用）
  - 「生成链接」按钮

#### Scenario: 生成成功

- **WHEN** 点击生成
- **THEN** 调 POST `/share`
- **AND** 成功后 Modal 内展示 share_url（大字号 + 复制按钮）+ expires_at
- **AND** 「关闭」按钮关闭后无法再查看链接

### Requirement: 导出下拉

系统 SHALL 在 RunDetail 顶部「导出」下拉提供 JSON / CSV / Markdown 三种格式，用 file-saver 保存到本地。

#### Scenario: 导出格式

- **WHEN** 用户点击「导出 JSON」
- **THEN** fetch GET `?format=json`
- **AND** Blob 用 file-saver 保存为 `eval-{rid}.json`

#### Scenario: Markdown 报告

- **WHEN** 用户点击「下载 Markdown 报告」
- **THEN** fetch GET `?format=markdown`
- **AND** 保存为 `.md` 文件

### Requirement: @ant-design/charts 集成

系统 SHALL 集成 `@ant-design/charts`（按需引入 Line / Column / Box / Bar / Tiny Line），主题色对齐 antd token。

#### Scenario: 按需引入

- **WHEN** 组件使用图表
- **THEN** 仅导入对应图表（`import { Line } from '@ant-design/plots'`）
- **AND** 不引入完整 echarts

#### Scenario: 主题色

- **WHEN** 渲染图表
- **THEN** 颜色调色板使用 antd token：
  - primary: #1677FF
  - success: #22C55E
  - error: #EF4444

#### Scenario: Tiny Line 7 天趋势

- **WHEN** ScenarioList 右侧渲染 sparkline
- **THEN** 使用 Tiny Line（极简，无坐标轴）
- **AND** 高度固定 60px

### Requirement: 监控外置到 Grafana

系统 SHALL 在 v0.1 不在 Web 实现监控面板，指标可视化全部由外部 Grafana Dashboard 承担。

#### Scenario: 监控入口

- **GIVEN** Agent 详情页设置 Tab
- **WHEN** 用户点击「打开监控面板」
- **THEN** 新窗口跳转 Grafana URL（配置 `config.grafana_base_url`）
- **AND** URL 带 `?var-agent_id={agent_id}` 自动过滤

#### Scenario: 缺省 Grafana 配置

- **WHEN** `grafana_base_url` 留空
- **THEN** Web 不显示「打开监控面板」按钮
- **AND** 用户可通过其他渠道访问 Grafana

### Requirement: Alert title 替换 message

系统 SHALL 将全仓 antd `Alert` 组件的 `message` prop 替换为 `title`（antd v5 后期 `message` 已弃用），消除控制台弃用警告。涉及登录页（删除）、聊天窗、一次性密钥弹窗、Agent 测试 Tab、评估对比/场景/运行详情、分享报告页等处。

#### Scenario: 全仓 Alert 使用 title

- **WHEN** 任何页面渲染 antd `Alert`
- **THEN** SHALL 使用 `title` prop 而非 `message` prop
- **AND** 浏览器控制台 SHALL NOT 出现 `[antd: Alert] message is deprecated` 警告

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

