## Why

系统已有完整的后端 MCP Hub 和 Skill Hub（全局注册表 + CRUD API + 对象存储 + agent 多对多关联），但存在三个问题：

1. **导航扁平、hub 不可见**：顶部一级只有「团队」「平台管理」两项，MCP/Skill 管理埋在 `/admin/*` 下且仅平台 admin 可见，普通用户不知道 hub 存在、也无法上传。
2. **agent 绑定流程是断的**：前端 `CapabilitiesSelector` 能选 skill/mcp，但 `ConfigTab`/`AgentNew` 的 `buildPayload` 显式丢弃了 `skills`/`mcp_servers`（`void skills; void mcp_servers`），且前端从未调用后端已存在的 `PUT /api/teams/:tid/agents/:name/{skills,mcp-servers}` 绑定端点；`GET /api/agents/:name` 的 `AgentResponse` 也不回显已绑定项。选了但不存。
3. **无个人维度**：所有 agent 强归属 team，头像下拉只有退出登录。

完整设计见 `docs/superpowers/specs/2026-06-30-topnav-hub-review-design.md`。

## What Changes

- **顶部一级导航**重构为 3 项：团队 / MCP Hub / Skill Hub。头像左侧加管理员入口（仅 `is_platform_admin` 可见，跳 `/admin` 控制台）。头像下拉承载账号设置 + 退出登录。
- **MCP/Skill Hub 提升至顶部一级**（`/skills`、`/mcp-servers`），全员可浏览已发布项。
- **审核模型**：`skills_registry`/`mcp_servers` 新增 `status`(pending/published/rejected) + `reviewed_by`/`reviewed_at`/`reject_reason` 列。保留 `enabled` 作下架开关。任何登录用户可上传（`status=pending`），平台 admin 上传直发 `published`；仅 admin 可审核/下架。已发布对全员可见，待审核仅本人 + admin 可见。
- **写权限放开**：MCP 写从 platform-admin-only 放开为任何登录用户上传（pending）；skill 同理。
- **agent 绑定流程修复**：`AgentResponse` 加 `Skills`/`MCPServers` 字段并回显；`ConfigTab` 保存时调 `PUT .../agents/:name/{skills,mcp-servers}`；`AgentNew` 创建向导去掉 skill/mcp 选择（后绑）；绑定端点校验项必须 `published AND enabled`。
- **管理员控制台** `/api/admin/*`（全部 `RequirePlatformAdmin`）：管理 team/skill/mcp（审核/下架/强制删）+ 用户管理（授予/撤销 admin、封禁、软删）。
- **用户封禁/删除**：`users` 表加 `is_banned`/`banned_at`/`banned_reason`/`deleted_at` 列。封禁走登录 + JWT 中间件拦截；删除用软删保外键完整性。禁止自损操作（删/封/撤 admin 自己）。
- **路由重构**：`/teams` 为团队列表入口（卡片），点团队卡片进 `/teams/:tid/*` 工作空间侧栏（6 项子页：overview/agents/members/models/usage/settings）；登录后 redirect 到 `/teams`（非直达首个团队）；0 团队 `/onboarding`。
- **migration 0014**：skills_registry + mcp_servers 加 status/review 字段；users 加封禁/软删字段。现存 `enabled=true` 数据置 `status='published'` 向后兼容。
- **作废** `redesign-web-workspace-nav`（archive），本 change 取代之，保留其 Team 6 子页拆分设计。

## Capabilities

### New Capabilities
<!-- 无新增 capability，全部修改现有 -->

### Modified Capabilities
- `web-frontend`: 顶部一级导航重构（3 项 + admin 入口 + 头像下拉）；路由结构重构（团队列表入口 + Team 6 子页 + `/skills`/`/mcp-servers` hub 页 + `/admin/*` 控制台）；Hub 页（已发布/我上传的）；Admin 控制台（用户/团队/skill/mcp 审核）；Agent 创建向导去 skill/mcp；ConfigTab 绑定修复。
- `plugin-system`: skills_registry/mcp_servers 加审核状态字段；注册表管理 API 写权限放开 + 审核/下架端点；Worker 加载只取 published；Skill/MCP CRUD Handler 权限调整；agent 绑定端点校验 published；AgentResponse 回显绑定项；错误码补充。
- `database-schema`: migration 0014 — skills_registry/mcp_servers 加 status/review 列；users 加 is_banned/deleted_at 列。
- `team-rbac`: 平台 Admin 跨 Team 端点扩展为 `/api/admin/*` 控制台（含用户管理）；用户封禁/软删；JWT 中间件拦截封禁用户；禁止自损操作。

## Impact

- **前端代码**：`web/config/routes.ts`（重构）、`web/src/app.tsx`（顶部导航 + admin 入口 + 头像下拉 + menu.request 工作空间侧栏）、`web/src/pages/Hub/`（新建 Skills/MCPServers）、`web/src/pages/Admin/`（新建 AdminUsers/AdminSkills/AdminMCPs，AdminTeams 复用）、`web/src/pages/Teams/`（新建 TeamOverview/TeamAgents/TeamUsage，改造 TeamModels/TeamMembers/TeamSettings 独立路由，废弃 TeamDetail）、`web/src/pages/agents/AgentNew.tsx`（去 skill/mcp）、`web/src/pages/agents/tabs/ConfigTab.tsx`（绑定修复）、`web/src/components/agent/CapabilitiesSelector.tsx`（加 mode prop）、`web/src/access.ts`。
- **后端代码**：`internal/plugin/handler/`（skill/mcp 写权限放开 + 审核/下架 handler）、`internal/plugin/loader.go`（加载加 status 过滤）、`internal/plugin/store` 查询（status/scope 过滤 + Review/SetVisibility）、`internal/agent/`（AgentResponse 回显 + 绑定端点校验）、`internal/admin/`（新增用户管理 handler）、`internal/rbac/`（封禁拦截中间件）、`internal/auth/`（登录封禁检查）。
- **数据库**：migration 0014（skills_registry/mcp_servers 加列 + users 加列 + 数据回填）。
- **依赖**：`add-team-usage-aggregation` 的 `GET /api/teams/:tid/usage`（TeamUsage 页，软依赖）；`redesign-web-forms-and-avatar` 的 `/settings` 页（本 change 只声明路由占位 + 头像下拉入口）。
- **作废**：`redesign-web-workspace-nav`（archive）。
