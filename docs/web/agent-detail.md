# Agent 详情页

Agent 详情页（`/agents/:name/*`）是 Agent 全生命周期管理入口，6 个 Tab 按 RBAC 隐藏。

## Tab 结构

| Tab | 路径 | 显示条件 | 内容 |
|-----|------|---------|------|
| 配置 | `/agents/:name/config` | read+ 或 Team Owner | SOUL.md 编辑 + 模型 + 能力 + 推理参数 |
| 测试 | `/agents/:name/test` | write+ 或 Team Owner | 沙盒聊天（SSE 流式） |
| API | `/agents/:name/api` | admin 或 Team Owner | Bearer Token + AK/SK + curl 示例 |
| 日志 | `/agents/:name/logs` | read+ 或 Team Owner | run 调用历史 + 详情抽屉 |
| 评估 | `/agents/:name/eval` | read+ 或 Team Owner | 占位壳（`add-web-eval-panel` 接管） |
| 设置 | `/agents/:name/settings` | admin 或 Team Owner | 可见性 + 配额 + 危险操作 |

默认 Tab = 配置。Tab URL 同步，刷新保持当前 Tab。直接访问无权限 Tab 自动跳第一个有权限 Tab。

## 权限模型

权限基于 `AgentResponse.current_user_role`（后端 `resolveCallerRole` 解析）：

- 平台 Admin / Team Owner → 短路为 `admin`
- 否则 → `agent_members.role`（admin/write/read）

前端 `effectiveRole` = Team Owner 短路为 admin，否则 current_user_role。

## header 按钮

按 Agent status 显隐：

- `draft` + write+ → 「发布」
- `published` + admin → 「停用」「归档」
- `disabled` + admin → 「归档」

## 创建向导

`/teams/:tid/agents/new` —— 4 步 StepsForm：

1. 基本信息（name + description + visibility）
2. SOUL.md（SoulEditor + 模板下拉）
3. 模型与能力（model + tool_groups + skills + mcp_servers）
4. 完成（「保存草稿」跳 /config / 「保存并发布」弹凭证跳 /api）

## 相关文件

- `web/src/pages/agents/AgentDetail.tsx` —— 总览（ProTabs + 权限隐藏 + URL 同步）
- `web/src/pages/agents/AgentNew.tsx` —— 创建向导
- `web/src/pages/agents/tabs/*` —— 6 Tab
- `web/src/components/{chat,agent}/*` —— ChatWindow / SoulEditor / CredentialPanel / RunDetailDrawer 等
- `web/src/hooks/{useSSE,useAgentEvents}.ts` —— SSE 通用 Hook + 沙盒事件流封装
- 后端：`internal/agent/handler/runs.go`（list/detail runs）+ `resolveCallerRole`（current_user_role）
