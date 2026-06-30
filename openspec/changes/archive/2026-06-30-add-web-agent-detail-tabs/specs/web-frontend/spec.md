# Spec Delta: web-frontend

## ADDED Requirements

### Requirement: Agent 创建向导

系统 SHALL 在 `/teams/:tid/agents/new` 提供 4 步向导（ProForm.StepsForm）创建 Agent，最后一步选择「保存草稿」或「保存并发布」。

#### Scenario: 步骤定义

- **WHEN** 进入向导
- **THEN** 4 步：
  - Step 1: 基本信息（name 必填 + description + visibility 单选）
  - Step 2: SOUL.md（Monaco 编辑器 + 「使用模板」下拉，"翻译助手"/"内容改写"等）
  - Step 3: 模型与能力（model 必选下拉 + tool_groups + skills + mcp_servers 多选）
  - Step 4: 完成（预览 + 「保存草稿」/「保存并发布」按钮）

#### Scenario: 保存草稿

- **WHEN** 用户在 Step 4 点击「保存草稿」
- **THEN** 调 POST `/api/teams/{tid}/agents` (status=draft)
- **AND** 成功后跳 `/agents/{name}/config`

#### Scenario: 保存并发布

- **WHEN** 用户点击「保存并发布」
- **THEN** 依序 POST + POST `/publish`
- **AND** publish 成功后弹出「凭证一次性展示」Modal（含 SK + default Bearer Token）
- **AND** Modal 关闭后跳 `/agents/{name}/api`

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

系统 SHALL 在 ConfigTab 用 ProForm 实现 Agent 全配置编辑，按 spec 6 个分组。

#### Scenario: 分组结构

- **GIVEN** ConfigTab
- **THEN** 表单分组依序：
  - 基本信息（name 只读、description、avatar URL）
  - SOUL.md（SoulEditor 双栏组件）
  - 模型选择（model 下拉 + fallback 下拉，数据源 useTeamModelList）
  - 推理参数（thinking_enabled Switch、reasoning_effort 单选 low/medium/high）
  - 能力（CapabilitiesSelector 组件 tool_groups + skills + mcp_servers）
  - 子代理（subagent_enabled Switch + max_concurrent_subagents InputNumber 1-10）
  - extra_config（Monaco JSON 编辑器，可选展开）

#### Scenario: visibility 不在 ConfigTab

- **GIVEN** visibility 改动需要 Admin 权限
- **WHEN** 进入 ConfigTab
- **THEN** SHALL NOT 展示 visibility 字段
- **AND** visibility 修改在 SettingsTab

#### Scenario: 保存按钮

- **WHEN** 用户点击「保存」
- **THEN** 调 PATCH `/api/agents/{name}`
- **AND** 成功 message.success("配置已保存")

#### Scenario: 首次发布凭证

- **WHEN** status=draft 且点击「保存并发布」
- **THEN** 调 PATCH + POST `/publish`
- **AND** publish 响应含 `secret_key` 和 `default_bearer_token` → 弹出 Modal 一次性展示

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
