# web-frontend Specification

## Purpose

agentmesh Web 端：基于 **Ant Design Pro V6 + Umi 4 + React 19 + TypeScript** 构建。覆盖 Team 管理、Agent CRUD、沙盒测试、API 凭证、日志查看、评估面板、设置等所有 v0.1 范围内的 UI 能力。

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
/login                    ← GitHub OIDC 登录入口
/auth/callback            ← OIDC 回调（接 JWT 后跳转）
/onboarding               ← 首次登录无 Team 时的引导
/teams                    ← Team 列表
/teams/:tid               ← Team 下的 Agent 列表
/teams/:tid/members       ← Team 成员管理
/teams/:tid/models        ← Team 模型管理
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
```

#### Scenario: 路由守卫

- **WHEN** 用户访问受保护路由但 JWT 缺失或过期
- **THEN** 重定向到 `/login`
- **AND** 登录后跳回原路由

#### Scenario: 平台 Admin 路由

- **WHEN** 访问 `/admin/*` 但 `is_platform_admin=false`
- **THEN** 渲染 403 页面，附返回首页按钮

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

系统 SHALL 在配置 Tab 提供 Agent 全配置编辑表单。

#### Scenario: 表单分组

- **GIVEN** 配置 Tab
- **THEN** 表单分组：
  - 基本信息（name 只读，description、avatar）
  - SOUL.md（Monaco Editor + Markdown 预览双栏）
  - 模型（下拉选择 Team 模型池 + fallback 模型）
  - 推理参数（thinking_enabled、reasoning_effort）
  - 能力（tool_groups 多选、skills 多选、mcp_servers 多选）
  - 子代理（subagent_enabled、max_concurrent_subagents）
  - extra_config（JSON 编辑器，可选）

#### Scenario: 保存与发布

- **WHEN** 用户点击「保存」
- **THEN** 调 `PATCH /api/agents/:name` 提交全部字段
- **AND** 成功后 message.success
- **AND** 若 Agent status=draft，额外显示「保存并发布」按钮，调 `/publish` 端点

---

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
