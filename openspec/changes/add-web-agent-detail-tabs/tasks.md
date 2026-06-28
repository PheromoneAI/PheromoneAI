# Tasks

## 1. 路由配置

- [ ] 1.1 `web/config/routes.ts` 新增：
  - `/teams/:tid/agents/new` → AgentNew
  - `/agents/:name` → AgentDetail（默认 redirect to /config）
  - `/agents/:name/config` → ConfigTab
  - `/agents/:name/test` → TestTab
  - `/agents/:name/api` → ApiTab
  - `/agents/:name/logs` → LogsTab
  - `/agents/:name/eval` → EvalTab（壳，正常导航由 add-web-eval-panel 接管）
  - `/agents/:name/settings` → SettingsTab

## 2. AgentDetail 总览

- [ ] 2.1 `web/src/pages/agents/AgentDetail.tsx`：
  - ProPageContainer + ProTabs
  - 顶部 header：avatar、name、status 徽章、可见性 Tag
  - 头部右侧：「保存」 / 「发布」 / 「停用」 / 「归档」按钮（按 status 显隐）
  - Tab 列表按权限隐藏：
    - 测试 Tab：write 以上
    - API / 设置 Tab：admin / Team Owner
  - Tab URL 同步：`/agents/{name}/{tab}`，刷新保持

## 3. AgentNew 创建向导

- [ ] 3.1 `web/src/pages/agents/AgentNew.tsx`（ProForm.StepsForm）：
  - Step 1: 基本信息（name + description + visibility 单选）
  - Step 2: SOUL.md（Monaco 编辑器 + 模板下拉"翻译助手"/"内容改写"等）
  - Step 3: 模型与能力（model 下拉 + tool_groups 多选 + skills 多选 + mcp_servers 多选）
  - Step 4: 完成（预览 + 「保存草稿」/「保存并发布」）
- [ ] 3.2 提交 POST `/api/teams/{tid}/agents` + 可选 publish
- [ ] 3.3 完成后跳 `/agents/{name}/config`

## 4. ConfigTab

- [ ] 4.1 `src/pages/agents/tabs/ConfigTab.tsx`：
  - ProForm（非 ModalForm，直接页面表单）
  - 分组：
    - 基本信息（name 只读、description、avatar）
    - SOUL.md（Monaco + Markdown 预览，使用 SoulEditor 组件）
    - 模型选择（Team 模型下拉 + fallback 模型下拉）
    - 推理参数（thinking_enabled Switch、reasoning_effort 单选）
    - 能力（CapabilitiesSelector：tool_groups + skills + mcp_servers）
    - 子代理（subagent_enabled Switch + max_concurrent_subagents Number）
    - extra_config（Monaco JSON 可选）
- [ ] 4.2 「保存」调 `PATCH /api/agents/{name}`
- [ ] 4.3 「保存并发布」调 PATCH + POST publish；首次发布弹出「Secret Key + Bearer Token」一次性显示 Modal
- [ ] 4.4 visibility 在 ConfigTab 不可改（移到 SettingsTab）

## 5. SoulEditor 组件

- [ ] 5.1 `src/components/agent/SoulEditor.tsx`：
  - 左右分栏，左 Monaco（language=markdown），右 react-markdown 预览
  - 工具栏：模板插入 / 字数统计 / Fullscreen
  - 高度自适应（默认 600px）

## 6. CapabilitiesSelector 组件

- [ ] 6.1 `src/components/agent/CapabilitiesSelector.tsx`：
  - 三个 ProFormSelect (mode=multiple)：tool_groups、skills、mcp_servers
  - 数据源：
    - tool_groups：`GET /api/tool-groups`（v0.1 hardcode "web"/"file" 或从后端 endpoint 拿）
    - skills：`GET /api/skills?source=builtin|organization`
    - mcp_servers：`GET /api/mcp-servers`
  - 三态支持：留空（null）= 继承全部，[] = 全禁，[...] = 仅指定
  - tooltip：解释三态语义

## 7. TestTab（沙盒聊天）

- [ ] 7.1 `src/pages/agents/tabs/TestTab.tsx`：
  - 顶部提示 Banner: 「沙盒测试不消耗 Agent API 配额，不写入用户记忆」
  - 主体：ChatWindow 组件
  - 右侧抽屉：「查看 State」（展示 eino state 调试用，v0.1 占位）

## 8. ChatWindow 组件

- [ ] 8.1 `src/components/chat/ChatWindow.tsx`：
  - 消息列表（虚拟滚动 if > 100 条）
  - 输入框 + 发送（Enter 发送 / Shift+Enter 换行）
  - 「重置」按钮（新建 thread_id）
  - 顶部统计：当前 thread 消耗 Token + 平均延迟
- [ ] 8.2 发送流程：
  - 用 useAgentEvents Hook 建立 SSE 连接到 `/api/agents/{name}/sandbox/runs/stream`
  - 实时渲染事件流
  - 收到 end 事件后允许下一轮输入

## 9. MessageBubble + ToolCallCard

- [ ] 9.1 `src/components/chat/MessageBubble.tsx`：
  - 区分 role：user (蓝色右对齐) / assistant (灰白左对齐) / system (淡黄居中)
  - 支持 thinking 灰色斜体
  - 支持 tool_call / tool_result 嵌套渲染
- [ ] 9.2 `src/components/chat/ToolCallCard.tsx`：
  - 折叠卡片，标题 "🛠 调用 web_search"（v0.1 用文字图标"[Tool]"避免 emoji）
  - 展开后两栏：input / output (JSON 渲染)
  - 状态：loading / success / error

## 10. useSSE Hook

- [ ] 10.1 `web/src/hooks/useSSE.ts`：
```typescript
export function useSSE<T = unknown>(
  url: string,
  options?: { onEvent?: (e: T) => void; onError?: (err: Error) => void; lastEventId?: string }
): { events: T[]; status: 'connecting'|'open'|'closed'|'error'; close: () => void }
```
- [ ] 10.2 内部 EventSource，自动重连（浏览器默认行为）
- [ ] 10.3 注意：EventSource 无法自定义 Auth header（浏览器限制）
  - 解决：URL 拼接 `?token=jwt` 或后端用 cookie session
  - v0.1 采纳：登录后通过 httpOnly cookie 或简单 query token
- [ ] 10.4 Auth header 由后端从 query 解析（add-gateway-sse-and-sandbox 修改：sandbox 端点接受 `?token=` 兜底）

## 11. useAgentEvents 封装

- [ ] 11.1 `web/src/hooks/useAgentEvents.ts`：
  - 包装 useSSE，类型化为 RunEvent
  - 提供 `sendMessage(text)` 方法（fetch POST 启动 + SSE 监听 run_id）
  - 维护 messages 状态数组

## 12. ApiTab

- [ ] 12.1 `src/pages/agents/tabs/ApiTab.tsx`：
  - 区块 1：Bearer Token 管理
    - ProTable 列出 token (name, prefix, scopes, expires_at, last_used_at, 操作)
    - 「创建 Token」按钮 → ModalForm
    - 创建成功后 Modal 显示完整 token + 「我已复制」复选框（须勾选才允许关闭）
  - 区块 2：AK/SK 管理（仅 Agent Admin / Team Owner）
    - 显示 access_key 全文 + 复制按钮
    - 「查看 SK」按钮（二次验证弹窗 → 调 /access-key/reveal）
    - 「重置 AK/SK」按钮 + 二次确认 → 显示新 SK Modal
  - 区块 3：curl 示例
    - Tab 切换 Bearer / HMAC
    - 模板填充实际 AK，SK 显示 ***
    - 提供「复制完整命令」按钮

## 13. CredentialPanel 组件

- [ ] 13.1 `src/components/agent/CredentialPanel.tsx`：
  - 封装 Bearer + AK/SK 操作
  - 复用 verification-token 流程：reveal SK 前调 `POST /api/auth/verification-token` 获取短 token

## 14. LogsTab

- [ ] 14.1 `src/pages/agents/tabs/LogsTab.tsx`：
  - ProTable
  - 列：created_at、run_id (复制按钮)、source (web/api/a2a)、status、duration_ms、total_tokens、caller、操作
  - 过滤：时间范围、status、source、event_type
  - 默认最近 7 天倒序
- [ ] 14.2 点击行 → RunDetailDrawer 右侧抽屉
- [ ] 14.3 数据源：`GET /api/agents/{name}/runs?...`（v0.1 复用 add-schema 表，无专门 handler）

## 15. RunDetailDrawer

- [ ] 15.1 `src/components/agent/RunDetailDrawer.tsx`：
  - 顶部：run_id、status、duration、tokens、caller
  - Tab 切换：「事件流」「最终输出」「Metadata」
  - 事件流：按 seq 顺序展示 token / thinking / tool_call / tool_result
  - 最终输出：完整 output_json + Markdown 渲染
  - Metadata：JSON 树状展示
  - 底部「复制到沙盒」按钮（把 input 复制到 TestTab）

## 16. SettingsTab

- [ ] 16.1 `src/pages/agents/tabs/SettingsTab.tsx`：
  - 区块 1：可见性
    - 单选 Private / Public
    - 改为 Public 弹出二次确认（"该 Agent 将对全平台可见"）
  - 区块 2：使用配额
    - 启用 Switch + soft_limit Switch
    - 4 个 InputNumber: Token 总量+窗口、每用户每日、每用户每小时、RPM
    - 「查看使用统计」按钮跳 `/agents/{name}/quota/usage`
  - 区块 3：fallback 模型
    - 下拉选择备用模型
  - 区块 4：危险操作
    - 「停用」「归档」「删除」按钮
    - 删除要求二次输入 Agent name 确认

## 17. EvalTab 占位

- [ ] 17.1 `src/pages/agents/tabs/EvalTab.tsx`：
  - 渲染 Empty + 「打开评估面板」按钮跳 `/agents/{name}/eval/scenarios`
  - 真实实现由 add-web-eval-panel 接管

## 18. API hooks

- [ ] 18.1 `src/services/api/agent.ts`：useAgent / useUpdateAgent / usePublishAgent / useDisableAgent / useArchiveAgent / useDeleteAgent / useDuplicateAgent
- [ ] 18.2 `src/services/api/agentCredentials.ts`：useTokenList / useCreateToken / useRevokeToken / useAccessKey / useRevealSecretKey / useResetAKSK
- [ ] 18.3 `src/services/api/runs.ts`：useRunList / useRunDetail
- [ ] 18.4 `src/services/api/quota.ts`：useQuota / useUpdateQuota / useQuotaUsage / useQuotaHistory
- [ ] 18.5 `src/services/api/skill.ts`、`mcp.ts`：useSkillList / useMCPList（选择器数据源）

## 19. Monaco 集成

- [ ] 19.1 安装 `@monaco-editor/react` + `monaco-editor`
- [ ] 19.2 Webpack 配置 monaco workers（utoo 自动处理）
- [ ] 19.3 SoulEditor 默认 markdown 语法高亮
- [ ] 19.4 extra_config 编辑器 language=json
- [ ] 19.5 暗色模式 v0.1 不启用，固定 vs-light theme

## 20. 测试

- [ ] 20.1 unit test：
  - ChatWindow 渲染各事件类型
  - SoulEditor 编辑 → 预览同步
  - CredentialPanel reveal SK 流程（mock verification token）
- [ ] 20.2 集成测试：
  - 完整创建 → 配置 → 发布 → 沙盒测试 路径

## 21. 文档

- [ ] 21.1 docs/web/agent-detail.md：Tab 结构 + 权限模型
- [ ] 21.2 docs/web/sandbox.md：沙盒 SSE 协议 + 客户端示例
