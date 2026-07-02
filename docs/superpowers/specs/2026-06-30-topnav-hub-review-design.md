# 顶部一级导航 + Hub 提升 + 审核模型 设计

> 日期：2026-06-30
> 状态：设计已确认，待写实现计划
> 取代：`openspec/changes/redesign-web-workspace-nav`（作废 archive）

## 背景与动机

当前系统已有完整的后端 MCP Hub 和 Skill Hub（全局注册表 `mcp_servers` / `skills_registry` + CRUD API + 对象存储 + agent 多对多关联），但存在三个问题：

1. **导航扁平、hub 不可见**：顶部一级只有「团队」「平台管理」两项，MCP/Skill 管理埋在 `/admin/*` 下且仅平台 admin 可见，普通用户根本不知道 hub 存在，也无法上传。
2. **agent 绑定流程是断的**：前端 `CapabilitiesSelector` 能选 skill/mcp，但 `ConfigTab`/`AgentNew` 的 `buildPayload` 显式丢弃了 `skills`/`mcp_servers`（`void skills; void mcp_servers`），且前端从未调用后端已存在的 `PUT /api/teams/:tid/agents/:name/{skills,mcp-servers}` 绑定端点；同时 `GET /api/agents/:name` 的 `AgentResponse` 不回显已绑定项。选了但不存。
3. **无个人维度**：所有 agent 强归属 team，无「个人」概念，头像下拉只有退出登录。

## 目标 / 非目标

**目标：**
- 顶部一级导航重构为 **团队 / MCP Hub / Skill Hub** 三项；头像左侧加管理员入口（仅 admin）；头像下拉承载账号设置。
- MCP/Skill Hub 从 `/admin/*` 提升为顶部一级，**普通用户可上传**，引入**审核模型**（admin 审核 + 下架）。
- 修复 agent 绑定流程：`GET /api/agents/:name` 回显已绑定 skills/mcp_servers；`ConfigTab` 保存时调绑定端点。
- 管理员控制台 `/admin/*` 统一管理 用户/team/skill/mcp，含用户封禁/删除。
- 作废旧 spec `redesign-web-workspace-nav`，本设计取代之（保留其 Team 6 子页拆分）。

**非目标：**
- 团队级 hub 隔离（保持全局共享）。
- 跨团队「我的调用」个人聚合（调用是团队维度）。
- 硬删用户（用软删 `deleted_at` 保外键完整性）。
- `add-team-usage-aggregation` 后端（软依赖，usage 页可后置）。
- `/settings` 页实现（由 `redesign-web-forms-and-avatar` 实现，本 change 只声明路由占位）。

## 决策汇总

| 维度 | 决策 |
|---|---|
| 顶部一级导航 | 3 项：团队 / MCP Hub / Skill Hub |
| 团队入口 | 团队列表卡片，点进去才进工作空间侧栏 |
| 个人 | 不做成一级；头像下拉（账号设置 + 退出登录，不含 skill/mcp） |
| 平台 admin 入口 | 头像左侧的管理员入口（仅 admin 可见），进 `/admin` 控制台 |
| 上传权限 | 放开：任何登录用户可上传（`status=pending`）；admin 上传直发 `published` |
| 审核可见性 | 已发布对全员；待审核仅本人 + admin |
| hub 作用域 | 全局共享（保持现状全局表） |
| 审核状态字段 | 新增 `status` 列（pending/published/rejected），保留 `enabled` 作下架开关 |
| 用户删除 | 软删 `deleted_at` |
| agent 绑定 | 本 change 一起修；创建向导不选 skill/mcp（后绑），编辑态 ConfigTab 绑定 |
| 旧 spec | `redesign-web-workspace-nav` archive |

## 1. 导航骨架与路由

### 顶部一级导航

```
┌─────────────────────────────────────────────────────────────┐
│ pheromoneai   团队   MCP Hub   Skill Hub      [管理员]  [头像▾] │
└─────────────────────────────────────────────────────────────┘
```

- 顶部 3 项一级导航：**团队 / MCP Hub / Skill Hub**（由 `routes.ts` 驱动）
- **管理员入口**：仅 `is_platform_admin` 可见，位于头像左侧，跳 `/admin`。在 `app.tsx` 的 `rightContentRender` 注入。
- **头像下拉**：账号设置（跳 `/settings`）+ 退出登录。

### 路由结构

```
/teams                    ← 团队列表（顶部「团队」入口，卡片网格）
/teams/:tid               ← redirect → /teams/:tid/overview
/teams/:tid/overview      ← 团队概览（统计 + 最近活动 + 快捷操作）
/teams/:tid/agents        ← 团队下 Agent 列表
/teams/:tid/members       ← 成员管理
/teams/:tid/models        ← 模型管理
/teams/:tid/usage         ← 用量（软依赖 add-team-usage-aggregation）
/teams/:tid/settings      ← 团队设置（owner）
/teams/:tid/agents/new    ← 创建 Agent（向导，不选 skill/mcp）
/agents/:name[...]        ← Agent 详情（不变）

/skills                   ← Skill Hub（顶部一级，全员浏览已发布）
/mcp-servers              ← MCP Hub（顶部一级，全员浏览已发布）

/admin                    ← 管理员控制台（仅 is_platform_admin，hideInMenu）
  ├── /teams              ← 跨团队管理
  ├── /users              ← 用户管理（封禁/删除/授 admin）
  ├── /skills             ← Skill 审核/下架
  └── /mcp-servers        ← MCP 审核/下架

/settings                 ← 账号设置（头像下拉进入，由 forms-and-avatar 实现）
/share/eval/:token        ← 分享页（不变）
```

### 与既有 spec 的差异

- **作废** `redesign-web-workspace-nav`，本 change 取代。
- 保留旧 spec 的「Team 6 项子页拆分」(overview/agents/members/models/usage/settings)。
- 进入方式从"侧栏工作空间切换器"改为"团队列表卡片点进去"：进 `/teams/:tid/*` 后侧栏显示 6 项导航 + 顶部工作空间切换器（切团队）。
- 登录后 redirect：从"直达首个团队概览"改为"**进 `/teams` 团队列表**"。0 团队仍 `/onboarding`。
- MCP/Skill 从 `/admin/*` 提升为顶部一级；admin 审核能力留在 `/admin/skills`、`/admin/mcp-servers`。

## 2. 数据模型与审核状态（migration 0014）

### 新增 `status` 列（不复用 `enabled`）

`enabled` 语义是"曾经发布、临时下架"，与"从未发布、待审核"不同。混用会导致上传后立刻 `enabled=true` 绕过审核。两字段分离：

| 字段 | 含义 | 取值 |
|---|---|---|
| `status`（新增） | 审核生命周期 | `pending` / `published` / `rejected` |
| `enabled`（保留） | 下架开关 | admin 下架 = `false` |

### `skills_registry` 变更

```sql
ALTER TABLE skills_registry
  ADD COLUMN status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending','published','rejected')),
  ADD COLUMN reviewed_by UUID REFERENCES users(user_id),
  ADD COLUMN reviewed_at TIMESTAMPTZ,
  ADD COLUMN reject_reason TEXT;

UPDATE skills_registry SET status='published' WHERE enabled=true;
UPDATE skills_registry SET status='published' WHERE skill_source='builtin';
```

### `mcp_servers` 变更

```sql
ALTER TABLE mcp_servers
  ADD COLUMN status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending','published','rejected')),
  ADD COLUMN reviewed_by UUID REFERENCES users(user_id),
  ADD COLUMN reviewed_at TIMESTAMPTZ,
  ADD COLUMN reject_reason TEXT;

UPDATE mcp_servers SET status='published' WHERE enabled=true;
```

### `users` 变更（封禁/删除）

```sql
ALTER TABLE users
  ADD COLUMN is_banned BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN banned_at TIMESTAMPTZ,
  ADD COLUMN banned_reason TEXT,
  ADD COLUMN deleted_at TIMESTAMPTZ;
```

- **封禁**：`is_banned=true`，登录与 JWT 中间件拦截，现有 JWT 立即失效。
- **删除**：软删 `deleted_at`，保留外键完整性（用户创建的 team/skill/mcp/agent 引用不断）。删除后不能登录、列表不显示，其 skill/mcp `created_by` 标"已删除用户"。

### 可见性规则

| 场景 | 过滤条件 |
|---|---|
| hub 列表（全员） | `status='published' AND enabled=true` |
| 「我上传的」 | `created_by = 当前用户`（全状态） |
| admin 待审核 | `status='pending'`（全部） |
| agent 绑定可选 | `status='published' AND enabled=true` |
| worker 运行时加载 | `status='published' AND enabled=true` |

### 权限模型变更

| 操作 | 现在 | 改为 |
|---|---|---|
| 上传 skill | admin=builtin / 用户=organization | 任何登录用户，`status=pending`；admin 直发 `published` |
| 上传 mcp | 仅 platform admin | 任何登录用户，`status=pending`；admin 直发 `published` |
| 审核（pending→published/rejected） | 无 | 仅 platform admin |
| 下架（enabled=false） | admin | 仅 platform admin |
| 改/删自己的 | organization skill 仅本人 | 本人可改/删自己 `pending` 的；`published` 后改需 admin |
| 列表读 | 任何 JWT 用户 | 任何登录用户（只看 published） |

## 3. 后端 API

### Skill API（普通用户域 `/api/skills`）

| 方法 | 路径 | 权限 | 行为 |
|---|---|---|---|
| GET | `/api/skills` | 任何登录用户 | 列表，只返 `published AND enabled`；query `scope=mine` 返我的上传（全状态） |
| GET | `/api/skills/:sid` | 任何登录用户 | 详情；非 published 且非本人 → 404 |
| POST | `/api/skills` | 任何登录用户 | 上传 `status=pending`；admin 直发 `published` |
| PUT | `/api/skills/:sid` | 本人(pending) 或 admin | 修改 |
| DELETE | `/api/skills/:sid` | 本人(pending) 或 admin | 删除（有引用 409，admin force） |

### MCP API（普通用户域 `/api/mcp-servers`，写权限放开）

| 方法 | 路径 | 权限 | 行为 |
|---|---|---|---|
| GET | `/api/mcp-servers` | 任何登录用户 | 列表，只返 `published AND enabled`，**不返敏感 headers**；query `scope=mine` |
| GET | `/api/mcp-servers/:id` | 任何登录用户 | 详情；非 admin 看 redacted headers；非 published 非本人 → 404 |
| POST | `/api/mcp-servers` | **任何登录用户** | 上传 `status=pending`；admin 直发 `published` |
| PUT | `/api/mcp-servers/:id` | 本人(pending) 或 admin | 修改 |
| DELETE | `/api/mcp-servers/:id` | 本人(pending) 或 admin | 删除（有引用 409，admin force） |

### 管理员控制台 API（`/api/admin/*` — 全部 `RequirePlatformAdmin`）

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/admin/teams` | 跨团队列表（已存在） |
| GET | `/api/admin/skills` | 全部 skill（含 pending/rejected） |
| POST | `/api/admin/skills/:sid/review` | 审核 `pending→published/rejected`，body `{action, reason?}` |
| PATCH | `/api/admin/skills/:sid/visibility` | 下架/上架 `enabled` |
| DELETE | `/api/admin/skills/:sid` | admin 强制删除（force） |
| GET | `/api/admin/mcp-servers` | 全部 mcp（含 pending） |
| GET | `/api/admin/mcp-servers/:id/full` | admin 审核看完整配置（解密 headers） |
| POST | `/api/admin/mcp-servers/:id/review` | 审核 |
| PATCH | `/api/admin/mcp-servers/:id/visibility` | 下架/上架 |
| DELETE | `/api/admin/mcp-servers/:id` | admin 强制删除 |
| GET | `/api/admin/users` | 用户列表 |
| PATCH | `/api/admin/users/:uid` | 授予/撤销 platform admin |
| POST | `/api/admin/users/:uid/ban` | 封禁（body `{reason?}`） |
| DELETE | `/api/admin/users/:uid` | 软删 |

**禁止自损操作**：不能删自己、不能封禁自己、不能撤销自己的 platform admin（防失去管理员）→ 403 `cannot_modify_self`。

### Agent 绑定修复（后端）

- `internal/agent/types.go` `AgentResponse` 加 `Skills []AgentSkillRef`、`MCPServers []AgentMCPRef`。字段与导出结构一致：`AgentSkillRef{Name, Version}`、`AgentMCPRef{Name}`（复用 `ListAgentSkillRefs`/`ListAgentMCPRefs` 已有的 name+version / name 输出，不引新结构）。
- `toAgentResponse` 调 `ListAgentSkillRefs`/`ListAgentMCPRefs`（已存在，`agents.sql:165-180`）填充。
- 绑定端点 `PUT /api/teams/:tid/agents/:name/{skills,mcp-servers}` 加校验：绑定的项必须 `status='published' AND enabled=true`，否则 400 `skill_not_found`/`mcp_not_found`。

### store 查询变更

- `skills.sql`/`mcp_servers.sql`：list 加 `status`/`scope` 过滤分支；`ListEnabledSkillsForAgent`/`ListEnabledMCPServersForAgent` 加 `AND status='published'`（worker 加载兜底）。
- 新增 `ReviewSkill`/`ReviewMCPServer`、`SetSkillVisibility`/`SetMCPVisibility`。
- 新增 admin users：`ListAllUsers`、`SetUserPlatformAdmin`、`BanUser`、`SoftDeleteUser`。

## 4. 前端实现

### 顶部导航（`web/src/app.tsx`）

- ProLayout `layout: 'mix'` 保留；顶部 3 项由 `routes.ts` 驱动。
- `rightContentRender` 注入管理员入口（读 `currentUser.is_platform_admin`，可见时跳 `/admin`），位于头像左侧。
- `avatarProps` 扩展：账号设置（跳 `/settings`）+ 退出登录。

### 路由（`web/config/routes.ts`）

```ts
{ name: '团队', path: '/teams', icon: 'TeamOutlined', component: './Teams' }
{ name: 'MCP Hub', path: '/mcp-servers', icon: 'ApiOutlined', component: './Hub/MCPServers' }
{ name: 'Skill Hub', path: '/skills', icon: 'BookOutlined', component: './Hub/Skills' }

// 团队内子页 hideInMenu（侧栏 menu.request 生成）
{ path: '/teams/:tid', redirect: '/teams/:tid/overview' }
{ path: '/teams/:tid/overview', component: './Teams/TeamOverview', hideInMenu:true }
{ path: '/teams/:tid/agents', component: './Teams/TeamAgents', hideInMenu:true }
{ path: '/teams/:tid/members', component: './Teams/TeamMembers', hideInMenu:true }
{ path: '/teams/:tid/models', component: './Teams/TeamModels', hideInMenu:true }
{ path: '/teams/:tid/usage', component: './Teams/TeamUsage', hideInMenu:true }
{ path: '/teams/:tid/settings', component: './Teams/TeamSettings', hideInMenu:true }
{ path: '/teams/:tid/agents/new', component: './agents/AgentNew', hideInMenu:true }

{ name: '管理员', path: '/admin', component: './Admin',
  access: 'canPlatformAdmin', hideInMenu:true,
  routes: [
    { name: '团队', path: '/admin/teams', component: './Admin/AdminTeams' },
    { name: '用户', path: '/admin/users', component: './Admin/AdminUsers' },
    { name: 'Skill 审核', path: '/admin/skills', component: './Admin/AdminSkills' },
    { name: 'MCP 审核', path: '/admin/mcp-servers', component: './Admin/AdminMCPs' },
  ]
}
{ path: '/settings', component: './Settings', hideInMenu:true }
```

### 工作空间侧栏（团队内，`app.tsx` menu.request）

- 侧栏顶部：工作空间切换器（当前团队名 + 切换下拉，切团队跳 `/teams/:tid/overview`）。
- 下方：6 项团队内导航（概览/Agents/模型/成员/用量/设置，按权限显隐），当前页高亮。
- 当前 tid 从 `location.pathname` 解析。

### Hub 页（`web/src/pages/Hub/`）

`Skills.tsx` / `MCPServers.tsx` 共用布局：
- tab：「已发布 / 我上传的」。
- 「已发布」：卡片网格（name + 版本 + 来源 + 描述 + 查看详情）。
- 「我上传的」：我的上传（含 pending/published/rejected），状态标签 + 编辑/删除（pending 可改，published 只读）。
- 右上「上传」按钮 → 弹窗（skill: SKILL.md + 名称/描述/版本；mcp: name/transport/command/url/headers 表单）。

### Admin 控制台（`web/src/pages/Admin/`）

- **AdminUsers.tsx**：ProTable（user_id/用户名/显示名/是否 admin/状态/创建时间），操作：授予/撤销 admin、封禁（填原因）、删除。
- **AdminSkills.tsx**：待审核 + 全部 skill，操作：查看详情、通过/驳回（填原因）、下架/上架、强制删除。
- **AdminMCPs.tsx**：同上，审核时调 `/api/admin/mcp-servers/:id/full` 看完整配置。
- **AdminTeams.tsx**：复用现有。

### Agent 绑定修复（前端）

- **`AgentNew.tsx`**：创建向导去掉 skill/mcp 选择，capabilities 只留 tool_groups（继承全部开关 + web/file）。
- **`CapabilitiesSelector.tsx`**：加 `mode` prop（`'create'` 只显 tool_groups，`'edit'` 全显）。下拉选项过滤 `published AND enabled`（后端默认已过滤，前端兜底）。
- **`ConfigTab.tsx`**：保存时，除 `PATCH /api/agents/:name`（tool_groups），再调 `PUT /api/teams/:tid/agents/:name/skills` + `.../mcp-servers` 提交绑定。初始值从 `agent.skills`/`agent.mcp_servers`（后端回显）填充。

### access.ts

```ts
canPlatformAdmin: (currentUser) => !!currentUser?.is_platform_admin,
```

## 5. 错误处理

| 场景 | 响应 |
|---|---|
| 普通用户 GET 非 published 且非本人的 skill/mcp | 404 `not_found` |
| 普通用户改/删别人的、或改自己已 published 的 | 403 `forbidden` |
| 绑定 agent 时选了 pending/rejected/下架的 | 400 `skill_not_found`/`mcp_not_found` |
| 审核非 pending 状态的 | 409 `invalid_state` |
| 封禁/删除自己、撤自己 admin | 403 `cannot_modify_self` |
| 封禁用户带现有 JWT 访问 | 403 `user_banned` |
| 删除有引用的 skill/mcp（非 force） | 409 `resource_in_use` |
| MCP 上传 command/url 校验失败 | 400 `invalid_transport_config` |

## 6. 测试

**后端（Go）：**
- store：`status`/`scope` 过滤、`ReviewSkill`/`SetVisibility`、`ListAllUsers`/`SetUserPlatformAdmin`/`BanUser`/`SoftDeleteUser`。
- handler：普通 vs admin 可见性矩阵；上传→pending、admin 上传→published、审核流转；绑定端点拒绝 pending/下架项；封禁后 JWT 拒绝、删自己/撤自己 admin 拒绝；MCP redacted vs admin full。
- 集成：worker 加载只取 published。

**前端：**
- 顶部导航 admin 入口显隐。
- Hub 页已发布/我上传的 tab、上传弹窗、状态标签。
- AdminUsers 操作。
- ConfigTab 保存调绑定端点 + 回显。
- AgentNew 不含 skills/mcp Select。
- typecheck / lint / build。

## 7. 风险与缓解

| 风险 | 缓解 |
|---|---|
| MCP 写权限放开，恶意提交危险 command | pending 绝不被 worker 加载（store 查询 `status='published'` 兜底）；admin 审核是唯一发布路径；审核看 full 配置 |
| 软删用户后 skill/mcp `created_by` 悬空 | 不级联删，`created_by` 保留，前端显示"已删除用户" |
| 既有 `enabled` 数据迁移 | migration 把 `enabled=true` 全置 `status='published'` |
| 旧 spec `redesign-web-workspace-nav` 作废 | archive 该 change 目录；保留 Team 6 子页拆分设计 |
| 依赖 `add-team-usage-aggregation` | tasks 标注软依赖，usage 页可后置 |
| 与 `redesign-web-forms-and-avatar` 重叠（`/settings`） | `/settings` 由 forms-and-avatar 实现，本 change 只声明路由占位 + 头像下拉入口 |
| menu.request 与 routes.ts 菜单双重 | 团队子页全 `hideInMenu:true`；顶部 3 项由 routes.ts，团队内 6 项由 menu.request |

## 8. migration 顺序

- migration 0014（本 change）：`skills_registry` + `mcp_servers` 加 status/review 字段；`users` 加 is_banned/deleted_at。
- 现有最新迁移 0013（phase8-memory），本 change 从 0014 起。
