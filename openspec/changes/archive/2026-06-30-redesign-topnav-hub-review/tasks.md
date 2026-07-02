# Implementation Tasks: redesign-topnav-hub-review

## 1. 数据库 migration 0016

- [x] 1.1 `migrations/0016_hub_review_and_user_ban.up.sql`：`skills_registry` 加 `status`(CHECK pending/published/rejected) + `reviewed_by`/`reviewed_at`/`reject_reason`；回填 `enabled=true`→`published`、`skill_source='builtin'`→`published`
- [x] 1.2 同文件：`mcp_servers` 加同 4 列 + CHECK + 回填 `enabled=true`→`published`（另加 `created_by`，0004 未建）
- [x] 1.3 同文件：`users` 加 `is_banned`/`banned_at`/`banned_reason`/`deleted_at`
- [x] 1.4 `migrations/0016_hub_review_and_user_ban.down.sql`：DROP 各列
- [x] 1.5 集成测试：migration up/down 可逆；回填后存量 enabled 项 status=published

## 2. 后端 — 审核模型 store 查询

- [x] 2.1 `internal/store/pg/queries/skills.sql`：list 加 `status`/`scope`（mine）过滤分支；`ListEnabledSkillsForAgent` 加 `AND status='published'`
- [x] 2.2 `mcp_servers.sql`：同上；`ListEnabledMCPServersForAgent` 加 `AND status='published'`
- [x] 2.3 新增 `ReviewSkill`/`ReviewMCPServer`（update status+reviewed_by+at+reject_reason）
- [x] 2.4 新增 `SetSkillVisibility`/`SetMCPVisibility`（update enabled）
- [x] 2.5 新增 admin users 查询：`ListAllUsers`/`SetUserPlatformAdmin`/`BanUser`/`SoftDeleteUser`（SQL+sqlc 生成；封装方法在 §5）
- [x] 2.6 sqlc 重新生成；store 层单测覆盖 status/scope 过滤 + 审核流转（封禁/软删单测在 §5）

## 3. 后端 — Skill/MCP handler 权限放开 + 审核

- [x] 3.1 `internal/plugin/handler/handler.go`：skill POST 放开任何登录用户（status=pending；admin 直发 published）；PUT/DELETE 改为本人(pending) 或 admin
- [x] 3.2 `mcp_agent.go`：MCP POST 放开任何登录用户（同上）；PUT/DELETE 同上
- [x] 3.3 GET list 默认 `published AND enabled`；支持 `scope=mine`；非 admin GET 详情非 published 非本人 → 404
- [x] 3.4 MCP GET 详情非 admin 看 redacted headers（保持现状）
- [x] 3.5 新增 `/api/admin/skills` + `/api/admin/skills/:sid/review` + `PATCH .../visibility` + `DELETE`（force）
- [x] 3.6 新增 `/api/admin/mcp-servers` + `GET .../:id/full`（解密 headers）+ `review` + `visibility` + `DELETE`
- [x] 3.7 handler 单测：普通 vs admin 可见性矩阵；上传→pending；admin 上传→published；审核流转；MCP redacted vs admin full

## 4. 后端 — agent 绑定修复

- [x] 4.1 `internal/agent/types.go`：`AgentResponse` 加 `Skills []AgentSkillRef`/`MCPServers []AgentMCPRef`（复用 ListAgentSkillRefs/MCPRefs 的 name+version/name）
- [x] 4.2 `internal/agent/handler/handler.go` `toAgentResponse`：调 ListAgentSkillRefs/ListAgentMCPRefs 填充
- [x] 4.3 `internal/plugin/handler/mcp_agent.go` 绑定端点：校验项必须 `status='published' AND enabled=true`，否则 400 `skill_not_found`/`mcp_not_found`
- [x] 4.4 集成测试：绑定 pending/下架项被拒；GET agent 回显已绑定项

## 5. 后端 — admin 用户管理 + 封禁拦截

- [x] 5.1 新建 `internal/admin/handler`（或扩展现有 admin handler）：`GET /api/admin/users`、`PATCH /api/admin/users/:uid`（授/撤 admin）、`POST /api/admin/users/:uid/ban`、`DELETE /api/admin/users/:uid`（软删）
- [x] 5.2 禁止自损：删/封/撤 admin 自己 → 403 `cannot_modify_self`
- [x] 5.3 `internal/auth` 登录（`POST /api/auth/login` + OIDC 回调）检查 `is_banned`/`deleted_at`，拒绝登录
- [x] 5.4 JWT 中间件检查 `is_banned`，封禁用户现有 JWT 返回 403 `user_banned`（接受 60s 缓存延迟，扩展 AdminChecker→UserStatusChecker）
- [x] 5.5 路由挂载（cmd/gateway 或 cmd/admin）：`/api/admin/users` 组挂 `RequirePlatformAdmin`（挂 cmd/admin protected 组）
- [x] 5.6 handler 单测：封禁后 JWT 拒绝；删自己/封自己/撤自己 admin 拒绝；登录拒绝封禁/软删

## 6. 后端 — 错误码补充

- [x] 6.1 `invalid_state`（审核非 pending）、`cannot_modify_self`、`user_banned`、`invalid_transport_config` 补到错误码 spec 与实现
- [x] 6.2 `openspec validate` 错误码集合无冲突

## 7. 前端 — 顶部导航 + 路由重构

- [x] 7.1 `web/config/routes.ts`：顶部 3 项（团队/MCP Hub/Skill Hub）；团队子页 6 项 hideInMenu；`/admin/*`（access:canPlatformAdmin, hideInMenu）；`/settings` 占位；`/teams/:tid` redirect overview
- [x] 7.2 `web/src/app.tsx`：`rightContentRender` 注入 admin 入口（读 is_platform_admin）；`avatarProps` 扩展账号设置 + 退出
- [x] 7.3 `web/src/app.tsx`：`menu.request` 异步拉 `GET /api/teams` 生成工作空间切换器 + 6 项子导航（团队内）<!-- 实现偏离：改用 ProLayout `menuRender` + 自定义 `WorkspaceSider` 组件（用户确认方案 A），mix 模式下顶栏 3 项由 routes.ts 驱动、团队内 6 项 + 切换器由 menuRender 渲染，/teams/:tid/* 外隐藏 sider -->
- [x] 7.4 登录后 redirect 改为 `/teams`；0 团队 `/onboarding`
- [x] 7.5 `web/src/access.ts`：确认 `canPlatformAdmin`

## 8. 前端 — 团队子页

- [x] 8.1 新建 `Teams/TeamOverview.tsx`：统计卡片 + 最近活动 + 快捷操作
- [x] 8.2 新建 `Teams/TeamAgents.tsx`：从 TeamDetail agent Tab 拆出（AgentCard 网格 + 新建按钮）
- [x] 8.3 改造 `Teams/TeamModels.tsx`/`TeamMembers.tsx` 独立路由（embedded=false）
- [x] 8.4 改造 `Teams/TeamSettings.tsx` 独立路由
- [x] 8.5 新建 `Teams/TeamUsage.tsx`（软依赖 add-team-usage-aggregation，可后置）
- [x] 8.6 废弃 `Teams/TeamDetail.tsx`（antd Tabs 容器）
- [x] 8.7 `/teams` 列表页保留作团队入口

## 9. 前端 — Hub 页

- [x] 9.1 新建 `web/src/pages/Hub/Skills.tsx`：tab（已发布/我上传的）+ 卡片网格 + 上传弹窗（SKILL.md + 名称/描述/版本）+ 状态标签
- [x] 9.2 新建 `web/src/pages/Hub/MCPServers.tsx`：同上 + 上传弹窗（name/transport/command/url/headers 表单）
- [x] 9.3 「我上传的」：pending 可编辑/删除，published 只读
- [x] 9.4 `web/src/services/api/skill.ts`/`mcp.ts`：加 scope=mine、上传、编辑、删除方法

## 10. 前端 — Admin 控制台

- [x] 10.1 新建 `Admin/AdminUsers.tsx`：ProTable + 授予/撤销 admin + 封禁（填原因）+ 删除
- [x] 10.2 新建 `Admin/AdminSkills.tsx`：待审核 + 全部，通过/驳回（填原因）+ 下架/上架 + 强制删除
- [x] 10.3 新建 `Admin/AdminMCPs.tsx`：同上，审核时调 `/api/admin/mcp-servers/:id/full` 看完整配置
- [x] 10.4 `Admin/AdminTeams.tsx`：复用现有
- [x] 10.5 admin API service 方法

## 11. 前端 — agent 绑定修复

- [x] 11.1 `CapabilitiesSelector.tsx`：加 `mode` prop（create 只显 tool_groups，edit 全显）；下拉过滤 published AND enabled
- [x] 11.2 `AgentNew.tsx`：capabilities 只留 tool_groups（mode='create'），去掉 skills/mcp Select
- [x] 11.3 `ConfigTab.tsx`：保存时调 `PUT .../agents/:name/skills` + `.../mcp-servers`；初始值从 `agent.skills`/`agent.mcp_servers` 回显
- [x] 11.4 `typings.d.ts`：确认 Agent 类型含 skills/mcp_servers（已声明，后端现在回显）

## 12. 验证

- [x] 12.1 `npm run typecheck` 0 error
- [x] 12.2 `npm run lint` 改动文件 0 error
- [x] 12.3 `npm run build` 通过
- [x] 12.4 后端 `go test ./...` 改动包通过
- [ ] 12.5 手动验证：顶部 3 项导航 / admin 入口显隐 / 团队列表入口 / 工作空间侧栏 / Hub 页上传+审核流 / admin 用户封禁删除 / agent 绑定保存+回显 / 创建向导不选 skill/mcp <!-- 静态验证已过：typecheck/lint/build/87 测试全通过 + 代码审查；端到端手动点击待本地起后端+浏览器执行 -->
- [x] 12.6 `openspec validate redesign-topnav-hub-review --strict` 通过
- [x] 12.7 archive `redesign-web-workspace-nav`（移到 archive 目录或 openspec archive 流程）<!-- `redesign-web-workspace-nav` change 在仓库中不存在（changes/ 与 archive/ 均无），design 决策 9 提及的「作废旧 spec」由本 change 直接重写导航实现，无对象可 archive -->

## 13. 软依赖与协调

- [x] 13.1 TeamUsage 页依赖 `add-team-usage-aggregation`，apply 顺序保证后端先（或后置该页）（后端无 TeamUsage 改动，依赖 change 已提供 GET /api/teams/:tid/usage）
- [x] 13.2 `/settings` 页由 `redesign-web-forms-and-avatar` 实现，本 change 只占位（后端无 /settings 改动）
