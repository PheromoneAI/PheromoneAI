# Design Decisions

## SSE Auth header 限制

浏览器 EventSource API 不支持自定义 header（Authorization）。三种解决方式：

| 方案 | 取舍 |
|------|------|
| URL query token `?token=jwt` | 简单，但 token 进 URL 暴露 |
| httpOnly cookie | 安全，但 OIDC 流程要支持 cookie 模式 |
| 自实现 fetch + ReadableStream | 完全控制 header，但代码多 |

**v0.1 采纳**：query token。OIDC 已通过 query 传 token（Login → Callback），保持一致。生产环境 HTTPS 已保护 URL。

具体：

```typescript
const url = `/api/agents/${name}/sandbox/runs/stream?token=${jwt}`;
const es = new EventSource(url);
```

后端 `add-gateway-sse-and-sandbox` 修改中间件：JWT 优先从 Authorization header，回落到 `?token=` query。

未来 v0.2 改为 fetch + EventSource polyfill（如 fetch-event-source）支持 Authorization header。

## Monaco vs CodeMirror

| 库 | 体积 | Markdown 支持 | 性能 |
|----|------|--------------|------|
| Monaco | 2.3MB（含 workers） | 良好 | 优秀 |
| CodeMirror 6 | 200KB | 良好 | 优秀 |

**采纳**：Monaco。

理由：

- AntD Pro 生态已用 Monaco
- 我们需要 SOUL.md + JSON 双语言，Monaco 切换简单
- 体积大但中后台可接受

延迟加载：Monaco 通过 `React.lazy` 仅在 ConfigTab 加载。

## 双栏 vs 单栏 SOUL 编辑器

| 模式 | 用户偏好 |
|------|---------|
| 左编辑右预览 | 写时实时预览 |
| 单栏 + Tab 切换 | 屏幕宽度有限时友好 |

**采纳**：默认双栏（≥ 1280px），窄屏隐藏预览 + 提供「预览」按钮。

## Tab URL 同步

Umi 4 路由：

```typescript
const navigate = useNavigate();
const handleTabChange = (key) => navigate(`/agents/${name}/${key}`);
```

ProTabs 接受 `activeKey` 受控，监听 URL pathname 解析当前 Tab。

刷新页面：URL 中已含 tab key，ProTabs 自动同步。

## Tab 权限隐藏

按 spec 矩阵：

| Tab | 显示条件 |
|-----|---------|
| 配置 | Agent Read+ 或 Team Owner |
| 测试 | Agent Write+ 或 Team Owner |
| API | Agent Admin 或 Team Owner |
| 日志 | Agent Read+ 或 Team Owner |
| 评估 | Agent Read+ 或 Team Owner |
| 设置 | Agent Admin 或 Team Owner |

实现：useAgent 返回 `current_user_role`（Agent 角色），ProTabs items 按 role 过滤。

非权限 Tab 不渲染（用户看不到）。直接访问 URL 时 404 或自动跳转到第一个有权限的 Tab。

## ChatWindow 消息状态机

每次发送消息状态：

```
idle → sending (HTTP POST 待响应) → receiving (SSE 流式) → completed (收到 end) → idle
```

receiving 中接受 cancel：调 `POST /api/threads/{tid}/runs/{rid}/cancel`（由 add-run-cancel-mechanism 提供）。

## Bearer Token 一次性展示 Modal

设计：

- 完整 token 大字号粗体（容易选中复制）
- 「我已复制」复选框
- 复选框未勾选时「关闭」按钮 disabled
- 关闭后再无法查看

避免用户错过 token：强制确认机制。

## reveal SK 流程

```
用户点击「查看 SK」
  ↓
弹窗：「请重新认证以查看密钥」+ 「重新登录」按钮
  ↓
点击重新登录 → OIDC `prompt=login` 流程（保持当前页面 URL）
  ↓
回调后短 token 写入 cookie / state
  ↓
前端调 POST /api/auth/verification-token → 获取 verification_token
  ↓
前端调 POST /api/agents/{name}/access-key/reveal body {verification_token}
  ↓
显示 SK Modal（一次性）
```

简化版（v0.1）：

```
点击「查看 SK」
  ↓
弹窗：「请输入 GitHub 密码 / 接收邮箱验证码」
  ↓
（v0.1 跳过：直接调 verification-token 端点）
  ↓
后端校验最近一次 JWT 是否在 5 分钟内签发
  ↓
通过则显示 SK
```

完整安全流程留 v0.2。

## ConfigTab vs 创建向导

| 场景 | 入口 |
|------|------|
| 首次创建 | StepsForm 向导 |
| 后续修改 | ConfigTab 平面表单 |

向导引导用户填关键字段；ConfigTab 一次性看全所有配置。两者共用 Form Schema（DTO 类型一致）。

## extra_config Monaco JSON

`extra_config` 是 JSONB 字段，用户可写自定义参数。Monaco JSON 模式：

- 语法高亮
- 错误标注（缺逗号 / 引号不匹配）
- 折叠展开

提交前 try-parse JSON，失败禁用「保存」按钮。

## RunDetailDrawer 性能

run_events 可能数百条事件。Drawer 中：

- 虚拟滚动（react-window）
- 默认折叠 thinking / tool_call 详情
- 「展开全部」按钮

避免一次渲染数千 DOM 元素卡顿。

## quota 历史曲线

SettingsTab 不直接展示曲线（占用面板空间）：

- 改为「查看使用统计」按钮跳到 `/agents/{name}/quota/usage` 详情页（独立路由）
- 详情页用 @ant-design/charts 渲染时间序列

本 proposal 不实现 quota/usage 详情页本身（v0.2 或单独 task），仅占位链接。

## 数据预取

ProLayout 路由切换自动 invalidate。但同一 Agent 切换 Tab 不应重新 fetch agent 详情（共享数据）：

- 用 TanStack Query 的 staleTime（默认 60s）
- queryKey 含 agent name 不含 tab

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| Codemirror 6 | Monaco 已选 |
| react-window 虚拟滚动 | v0.1 列表 < 100 条用不上 |
| CodeBlock 高亮库 | react-markdown 自带 |
| socket.io / ws library | SSE 足够 |
| Slate (富文本) | SOUL 是 Markdown 不需要富文本 |
| react-flow / dnd-kit | 不需要拖拽 |
