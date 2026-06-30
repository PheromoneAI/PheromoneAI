## Context

系统已有完整的后端 MCP Hub 和 Skill Hub（`skills_registry`/`mcp_servers` 全局表 + CRUD API + 对象存储 + `agent_skills`/`agent_mcp_servers` 多对多关联），但 hub 埋在 `/admin/*` 仅平台 admin 可见；前端 `CapabilitiesSelector` 能选 skill/mcp 但保存时丢弃（`void skills; void mcp_servers`），且 `GET /api/agents/:name` 不回显已绑定项；导航扁平（顶部仅「团队」「平台管理」），无个人维度。

完整设计见 `docs/superpowers/specs/2026-06-30-topnav-hub-review-design.md`。

## Goals / Non-Goals

**Goals:**
- 顶部一级导航 3 项（团队/MCP Hub/Skill Hub）+ 头像左侧 admin 入口 + 头像下拉账号设置。
- MCP/Skill Hub 提升为顶部一级，全员浏览已发布。
- 审核模型：用户上传 pending → admin 审核 published/rejected + 下架。
- agent 绑定流程修复（回显 + 保存调绑定端点 + 创建向导不选）。
- `/api/admin/*` 控制台管理 team/skill/mcp + 用户封禁/软删。
- 路由重构：团队列表入口 + Team 6 子页工作空间侧栏。

**Non-Goals:**
- 团队级 hub 隔离（保持全局共享）。
- 跨团队「我的调用」个人聚合。
- 硬删用户（用软删 `deleted_at`）。
- `add-team-usage-aggregation` 后端（软依赖）。
- `/settings` 页实现（由 `redesign-web-forms-and-avatar` 实现）。

## Decisions

### 决策 1：顶部一级 3 项 + admin 入口在头像左侧（非一级导航）

- 顶部菜单由 `routes.ts` 驱动 3 项（团队/MCP Hub/Skill Hub）；admin 入口在 `app.tsx` 的 `rightContentRender` 注入（读 `is_platform_admin`），`hideInMenu:true` 不进顶部菜单。
- **理由**：admin 是角色能力而非业务域，不应与「团队/hub」并列成一级。头像左侧入口既显眼又不污染普通用户导航。
- **「个人」不做成一级**：账号设置走头像下拉，不引个人维度（agent 强归属 team，跨团队个人聚合是 Non-Goal）。

### 决策 2：团队入口是列表卡片，非直达首个团队

- 顶部「团队」→ `/teams` 团队列表卡片网格；点卡片进 `/teams/:tid/overview` 工作空间侧栏。
- 登录后 redirect 到 `/teams`（非旧 spec 的直达首个团队概览）。0 团队 `/onboarding`。
- **理由**：用户决策 B（团队列表入口）。与旧 spec「直达首个团队」有出入，本 change 覆盖。

### 决策 3：审核状态新增 `status` 列，不复用 `enabled`

- `status`(pending/published/rejected) 表达审核生命周期；`enabled` 保留作下架开关。
- **理由**：`enabled=false` 语义是「曾经发布、临时下架」，与「从未发布、待审核」不同。混用会导致上传后立刻 `enabled=true` 绕过审核。两字段分离清晰。
- 存量数据：`enabled=true` 全置 `status='published'`；`skill_source='builtin'` 置 `published`。

### 决策 4：MCP 写权限放开 + admin 审核是唯一发布路径

- 任何登录用户可上传 skill/mcp（`status=pending`）；admin 上传直发 `published`。仅 admin 可审核/下架。
- **风险缓解**：pending 绝不被 worker 加载（store 查询 `status='published'` 兜底）；admin 审核看 `/api/admin/mcp-servers/:id/full` 解密 headers；MCP 涉及 command/env/url 风险高于 skill 文本，但审核闸门保证运行时安全。

### 决策 5：可见性 — 已发布对全员，待审核仅本人 + admin

- hub 列表默认 `published AND enabled`；`scope=mine` 返本人全状态；admin 走 `/api/admin/*` 看 pending。
- **理由**：待审核项对其他用户无意义且可能含未审内容，不公开。

### 决策 6：`/api/admin/*` 全部 RequirePlatformAdmin，skill/mcp 审核独立端点

- admin 控制台 skill/mcp 审核走 `/api/admin/skills/:sid/review` 等，不混用 `/api/skills?scope=pending`。
- **理由**：权限边界清晰。`/api/admin/*` 全 admin，普通用户 `/api/skills` 只看 published。

### 决策 7：用户删除用软删 `deleted_at`

- 不硬删（用户创建的 team/skill/mcp/agent 有外键引用，硬删级联断）。软删后不能登录、列表不显示，`created_by` 保留标「已删除用户」。
- 封禁 `is_banned` 走登录 + JWT 中间件拦截，现有 JWT 立即失效。
- 禁止自损：不能删/封/撤 admin 自己 → 403 `cannot_modify_self`。

### 决策 8：agent 创建向导不选 skill/mcp，后绑

- `AgentNew` capabilities 只留 tool_groups；skill/mcp 在 `ConfigTab`（编辑态）绑定。
- **理由**：用户决策「创建时简单点，后面再绑定」。`CapabilitiesSelector` 加 `mode` prop（create 只显 tool_groups，edit 全显）。

### 决策 9：作废旧 spec，重写

- `redesign-web-workspace-nav` archive。保留其 Team 6 子页拆分设计，导航骨架按本 change 重做。

## Risks / Trade-offs

- [MCP 写权限放开，恶意提交危险 command] → pending 绝不被 worker 加载（store `status='published'` 兜底）；admin 审核唯一发布路径；审核看 full 配置。
- [软删用户后 skill/mcp `created_by` 悬空] → 不级联删，`created_by` 保留，前端显示「已删除用户」。
- [既有 `enabled` 数据迁移] → migration 把 `enabled=true` 全置 `status='published'` 向后兼容。
- [旧 spec 作废] → archive `redesign-web-workspace-nav`；保留 Team 6 子页拆分。
- [menu.request 与 routes.ts 菜单双重] → 团队子页全 `hideInMenu:true`；顶部 3 项由 routes.ts，团队内 6 项由 menu.request。
- [依赖 `add-team-usage-aggregation`] → tasks 标注软依赖，TeamUsage 页可后置。
- [与 `redesign-web-forms-and-avatar` 重叠 `/settings`] → `/settings` 由该 change 实现，本 change 只声明路由占位 + 头像下拉入口。

## Migration Plan

1. migration `0014_hub_review_and_user_ban.up.sql`：
   - `skills_registry` 加 `status`/`reviewed_by`/`reviewed_at`/`reject_reason` + CHECK + 回填 published。
   - `mcp_servers` 同上。
   - `users` 加 `is_banned`/`banned_at`/`banned_reason`/`deleted_at`。
2. down `0014_hub_review_and_user_ban.down.sql`：DROP 各列（status 回填不可逆，down 仅删列）。
3. 部署顺序：先 migration（加列 + 回填不影响现有），再后端（审核端点 + 写权限放开 + 绑定修复），再前端。
4. 回滚：down migration 删列；后端回滚写权限（MCP 回 admin-only）；前端回滚导航。

## Open Questions

无。
