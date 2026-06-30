# Change: Agent 详情页 6 Tab + SSE 沙盒聊天

## Why

`web-frontend` spec 定义了 Agent 详情页 6 个 Tab（配置 / 测试 / API / 日志 / 评估壳 / 设置）。本 proposal 实现除评估外的 5 个 Tab + 评估 Tab 的"入口壳"（评估面板内容由 `add-web-eval-panel`），并实现：

1. Agent 创建向导（`/teams/{tid}/agents/new`）
2. 配置 Tab：Monaco SOUL 编辑器 + 表单字段 + 保存/发布
3. 测试 Tab：内嵌聊天 + SSE 流式渲染 + 工具调用可视化
4. API Tab：Bearer Token 列表 + AK/SK + curl 示例
5. 日志 Tab：run 调用历史 ProTable + 详情抽屉
6. 设置 Tab：可见性 / 配额 / 危险操作
7. 评估 Tab：占位（"进入评估面板"按钮跳 add-web-eval-panel 的页面）

完成本 proposal 后用户可在 Web 完成 Agent 全生命周期（除评估外）。

## What Changes

- 新增页面：
  - `src/pages/agents/AgentNew.tsx` — 创建向导（多步 ProForm.StepsForm）
  - `src/pages/agents/AgentDetail.tsx` — 路由总览 + Tab 切换
  - `src/pages/agents/tabs/ConfigTab.tsx`
  - `src/pages/agents/tabs/TestTab.tsx`
  - `src/pages/agents/tabs/ApiTab.tsx`
  - `src/pages/agents/tabs/LogsTab.tsx`
  - `src/pages/agents/tabs/EvalTab.tsx` (壳)
  - `src/pages/agents/tabs/SettingsTab.tsx`
- 新增组件：
  - `src/components/chat/ChatWindow.tsx` — 沙盒聊天主体
  - `src/components/chat/MessageBubble.tsx` — token / thinking / tool_call 分样式
  - `src/components/chat/ToolCallCard.tsx` — 折叠工具调用
  - `src/components/agent/SoulEditor.tsx` — Monaco 双栏（编辑+预览）
  - `src/components/agent/CapabilitiesSelector.tsx` — Skills/MCP/ToolGroups 多选
  - `src/components/agent/CredentialPanel.tsx` — Bearer / AK / SK 操作
  - `src/components/agent/RunDetailDrawer.tsx` — log 详情
- 新增 hooks：
  - `src/hooks/useSSE.ts` — SSE 通用 Hook
  - `src/hooks/useAgentEvents.ts` — 沙盒事件流封装
  - `src/services/api/agent.ts`
  - `src/services/api/agentCredentials.ts`
  - `src/services/api/runs.ts`
  - `src/services/api/quota.ts`
  - `src/services/api/skill.ts`、`mcp.ts`（详情页选择器用）
- 添加 Monaco Editor 集成（@monaco-editor/react）
- react-markdown 集成（SOUL 预览）

## Impact

- 影响 spec：`web-frontend` ADDED Requirements（Agent 创建向导、Tab 权限隐藏规则、ChatWindow 组件结构、Monaco 集成、useSSE Hook 实现、Tab URL 同步）
- 影响代码：
  - 新建 `web/src/pages/agents/*`
  - 新建 `web/src/components/{chat,agent}/*`
  - 新建 `web/src/hooks/{useSSE,useAgentEvents}.ts`
  - 新建 `web/src/services/api/{agent,agentCredentials,runs,quota,skill,mcp}.ts`
  - 修改 `web/config/routes.ts`
  - 修改 `web/package.json`：增 `@monaco-editor/react`、`react-markdown`、`file-saver`

## Dependencies

- `add-web-auth-and-team-pages`（Pro Layout 已稳定）
- `add-agent-crud-lifecycle`（后端 Agent CRUD API）
- `add-agent-credentials`（后端凭证 API）
- `add-gateway-sse-and-sandbox`（后端沙盒 SSE）
- `add-rate-limit-quota`（后端 quota CRUD API）
- `add-plugin-registry`（Skill / MCP / Tool Groups 选择数据源）
- `add-model-management`（Team 模型下拉数据源）

## Non-goals

- 不实现评估面板内容（`add-web-eval-panel`）
- 不实现 Skill / MCP 注册表管理 UI（v0.2 / 平台 Admin 后续）
- 不实现 Channel 配置（v0.2）
- 不实现 Run 重放真实执行（仅展示历史事件，UI 上有"复制到沙盒"按钮）
- 不实现配额历史曲线（设置 Tab 仅提供链接到 quota/usage 详情页）
- 不实现 SOUL 模板市场（v0.2）
- 不实现 Agent Card 编辑（自动生成）
- 不实现多 Tab 内部状态同步（每个 Tab 独立 query）
