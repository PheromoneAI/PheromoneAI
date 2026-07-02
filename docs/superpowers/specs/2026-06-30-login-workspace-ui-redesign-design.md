# 登录页与工作空间 UI 重设计

**日期**：2026-06-30
**状态**：设计已与用户确认，待写实现计划
**范围**：前端 + 后端联动大改，设计后拆多个 SSD 前后端并行实现

## 1. 背景与目标

当前 pheromoneai 前端存在三类入门体验问题：

1. **登录页**：用 ProComponents `LoginForm`，devHint `Alert` 触发 antd 弃用警告（`message` 已弃用，应改 `title`）；默认是"JWT 直填"开发态表单；GitHub 登录在次要位置；登录按钮区域出现左右滚动条。
2. **左侧菜单**：静态两项（团队 / 平台管理），非平台管理员只剩"团队"一项，侧栏大片留白，整体很空。
3. **表单**：创建表单一次铺满所有字段，新手被高级选项吓退。

本次重设计目标：

- 登录页改为 Apple 浅色风格，用户名密码为主登录方式（后端本次实现），GitHub 作圆形次级选项；修复滚动条与 Alert 警告。
- 左侧菜单改为"工作空间切换器 + Team 内导航"模式，任何角色进来都有完整导航与首屏内容，不空。
- 所有创建/编辑表单统一"必填优先 + 高级折叠默认收起"风格，降低入门负担。
- Team/Agent/用户头像支持上传更换（后端新增上传接口）。

**后续任务（本次不做，已记录）**：浅色/深色/跟随系统主题切换。

## 2. 工作块总览

| # | 工作块 | 前端 | 后端 |
|---|---|---|---|
| ① | 登录页 Apple 浅色重设计 + 密码登录 | 重写 Login/index.tsx | `POST /api/auth/login` + 密码哈希 + migration |
| ② | 工作空间化菜单 + 路由重构 | 路由表 + 6 个 Team 子页 + menu.request | `GET /api/teams/:tid/usage` team 聚合 |
| ③ | 表单精简（统一风格） | AgentNew/AddModelForm/CreateTeamModal + 编辑页 | — |
| ④ | 图标上传 + 用户设置页 | `<AvatarUploader>` 组件 + 替换点 + `/settings` 页 | `POST /api/uploads` + `GET /api/uploads/{key}` + `PATCH /api/auth/me` |

## 3. 详细设计

### 3.1 登录页 Apple 浅色重设计 + 密码登录

**前端**（`web/src/pages/Login/index.tsx` 重写）：

- 外层：浅灰渐变背景 `linear-gradient(180deg, #f5f5f7, #e8e8ed)`，`minHeight:100vh`，flex 居中。
- 卡片：白底 `#fff`，细边框 `1px solid #d2d2d7`，`border-radius:16px`，宽度 `380px`，轻微 `box-shadow`。`box-sizing:border-box` + 固定宽度解决左右滚动条。
- 内容：极简 logo（圆角方块）→ 标题"登录到 PheromoneAI"→ 副标题"使用你的账户继续"→ 用户名/密码输入框（白底细边框圆角）→ 胶囊主按钮"登录"（`border-radius:980px`，`#0a84ff`）→ "或使用以下方式"分隔 → GitHub 圆形按钮（44px 圆，白底细边框）→ 底部"忘记密码？·需要帮助？"。
- **密码表单做实接线**：`handlePasswordLogin(username, password)` 调 `POST /api/auth/login`，校验/loading/错误展示按真实登录写，本次就接通后端。
- **GitHub 登录**：圆形按钮调现有 `handleGithubLogin`（跳 `/api/auth/github/start`），真正可用。
- **删除开发态**：删除 devHint Alert（同时消除 `message=` 弃用警告）+ 删除 JWT 直填表单 + 不保留任何开发者入口（因有密码登录）。
- **滚动条修复**：卡片固定宽度 + `global.less` 加 `html,body{overflow-x:hidden}` 全局兜底。
- **Alert 弃用警告全仓清理**：8 处 `Alert message=` 改 `title=`（ChatWindow/OneTimeSecretModal/TestTab/eval 三处/EvalReport 三处）。

**身份模型（模型 A：一个 user 多种登录方式）**：

GitHub 用户和用户名密码用户**是同一个 user**，只是登录方式不同。`users` 表加两个可空列：
- `username VARCHAR(64) UNIQUE NULL`——NULL = 纯 GitHub 用户未设用户名；非 NULL = 可用密码登录。唯一约束保证用户名不重复。
- `password_hash VARCHAR(128) NULL`——NULL = 未设密码；bcrypt。

登录路径：
- GitHub OAuth：按 GitHub 身份查 user（`Binder.BindOrCreate`），不涉及 username/password。
- 用户名密码：按 `username` 查 user，bcrypt 校验 `password_hash`。
- 两条路径汇到同一个 user，同样的 team/权限。不存在"两个账号合并"问题。

**后端**（密码登录）：

- migration `0015_users_password_hash.up.sql`：给 `users` 表加 `username VARCHAR(64)` + `password_hash VARCHAR(128)`，加 `username` 部分唯一索引 `WHERE username IS NOT NULL`（与 teams 名称唯一索引风格一致）。down 删除两列+索引。
- `internal/auth/types.go` 的 `User` 结构加 `Username`/`PasswordHash` 字段。
- `POST /api/auth/login`（进 `Routes()` 公开组，handler.go:65-69）：请求体 `{ username, password }` → 按 username 查 user → bcrypt 校验 `password_hash` → 签 JWT（复用现有 signer，24h TTL）→ 返回 `{ token }`。错误：用户不存在/密码错误/未设密码 统一 401 `invalid_credentials`（不区分避免枚举）。
- 密码哈希：bcrypt（cost 10，与 0006 eval_share_links 风格一致）。
- **设密入口**：GitHub 登录后，用户在设置页"设置用户名和密码"——填用户名（唯一校验，重名 409 `username_taken`）+ 密码，写入 `username` + `password_hash`。同一 user 即获得密码登录能力。走 `PATCH /api/auth/me`（见 §3.4，扩展支持改 `username`/`password`/`display_name`/`avatar`）。用户名设置后可改（同样唯一校验）。
- 本次不做：用户名密码直接注册（建号仍走 GitHub OAuth）、忘记密码邮件重置。

### 3.2 工作空间化菜单 + 路由重构

**侧栏结构**（ProLayout sider，`app.tsx` 的 `layout` 配置）：

- 用 `menu.request`（pro-components 3.1.12 支持，当前未用）异步拉 `GET /api/teams` 生成菜单。
- 顶部"工作空间切换器"：下拉显示当前 Team 名，切换 = 跳 `/teams/:tid/overview`。0 团队引导 `/onboarding`。
- 下方 Team 内导航（6 项一级路由）。当前 `:tid` 从 `location` 推算。
- 非平台管理员：只看到 6 项（不再有"平台管理"），首屏概览页有内容，不空。
- 平台管理员：侧栏底部多一项"平台管理"（`/admin/teams`，保持 `access:canPlatformAdmin`）。

**路由重构**（`web/config/routes.ts`）：

| 路由 | 组件 | 改造 | 权限 |
|---|---|---|---|
| `/teams` | Teams/index.tsx | 保留作"全部团队"入口；登录后 redirect 到首个 Team 概览 | 全员 |
| `/teams/:tid/overview` | Teams/TeamOverview.tsx | 新建：统计卡片 + 最近活动 + 快捷操作 | 全员 |
| `/teams/:tid/agents` | Teams/TeamAgents.tsx | 新建：从 TeamDetail agent Tab 拆出（AgentCard 网格 + 新建按钮） | 全员 |
| `/teams/:tid/models` | Teams/TeamModels.tsx | 改造：独立路由页（`embedded=false`，已支持） | owner/admin |
| `/teams/:tid/members` | Teams/TeamMembers.tsx | 改造：独立路由页（`embedded=false`，已支持） | owner/admin |
| `/teams/:tid/usage` | Teams/TeamUsage.tsx | 新建：用量全员可看 | 全员 |
| `/teams/:tid/settings` | Teams/TeamSettings.tsx | 改造：加独立路由 + 补改名 409 | owner |
| `/teams/:tid` | — | redirect → `/teams/:tid/overview` | — |

- `TeamDetail.tsx`（antd Tabs 容器）废弃，Tab 逻辑拆进各独立页。
- Agent 详情页 `/agents/:name` 及子 Tab 路由保持不变（表单精简触及 `AgentNew.tsx`，但不改其路由结构）。

**概览页**（`TeamOverview.tsx`）：统计卡片（Agents 数/成员数/模型数/本月调用）+ 最近活动（最近 N 条 runs，按 team 聚合）+ 快捷操作（新建 Agent / 邀请成员）。

**用量页**（`TeamUsage.tsx` + 后端 `GET /api/teams/:tid/usage`）：
- 后端新增 team 维度聚合：遍历 team 下 agents，聚合 runs 的 token/调用数 + quota 实时数据。store 方法加 `GetTeamUsage(ctx, teamID)`（`AdminRunStore`/`QuotaStore` 当前接口无 team 入参，需扩展）。
- 前端：总量卡片 + 各 Agent 调用排名 + 趋势图（`@ant-design/charts`）。

### 3.3 表单精简（统一风格）

**统一模式**：所有"创建"和"编辑"表单都套用"必填/常用优先 + 高级折叠默认收起"。抽 `<AdvancedSection title>` 通用折叠容器组件复用，保证视觉一致。

**新建 Agent 表单**（`web/src/pages/agents/AgentNew.tsx`，4 步 StepsForm）：
- Step 1 基本信息：`name`（必填）、`description`、`avatar`（上传组件）、`visibility`。
- Step 2 SOUL.md：`soul`（SoulEditor）。
- Step 3 模型与能力：`model_name` 主区；`thinking_enabled`/`reasoning_effort`/`subagent_enabled`/`max_concurrent_subagents`/`capabilities` 进高级折叠（Step 3 内部 Collapse 包裹）。
- Step 4 完成。

**新建模型表单**（`web/src/components/team/AddModelForm.tsx`，DrawerForm）：
- 主区（必填 + 常用）：`name`、`provider`、`model_name`、`api_key`、`api_base_url`。
- 高级折叠：`default_max_tokens`、`default_temperature`、`default_top_p`、`rate_limit_per_min`、`max_tokens_per_day`、`enabled`。

**新建 Team 表单**（`CreateTeamModal.tsx`）：
- 主区：团队名、显示名。
- 高级折叠：描述、头像（上传组件）。

**编辑表单**（Agent ConfigTab、TeamSettings）：同样高级折叠默认收起（用户明确编辑也折叠，避免页面数据项太多）。

**头像字段**：所有头像字段（纯上传，不保留 URL 手填兜底）。

### 3.4 图标上传

**后端新增**：

| 端点 | 用途 | 说明 |
|---|---|---|
| `POST /api/uploads` | 上传图片 | multipart `file`，校验 image/* + ≤2MB，写 MinIO，返回 `{ url: "/api/uploads/{key}" }`。key = RandomBase62 + 原扩展名。JWT 保护。 |
| `GET /api/uploads/{key}` | 代理读 | 从 MinIO 读 bytes 返回，`Content-Type` + `Cache-Control: immutable, max-age=31536000`。**公开访问不挂 JWT**（靠 key 不可猜测；登录页/分享页需展示头像）。 |
| `PATCH /api/auth/me` | 更新当前用户资料 | 接收 `{ username?, password?, display_name?, avatar? }`（全可选，部分 patch）。设密码时 bcrypt 写 `password_hash`；设/改 username 时唯一校验，重名 409 `username_taken`。进 `MeRoute()` JWT 组（handler.go:73-75）。 |

- **存储**：复用 `internal/storage.ObjectStore`（MinIO），**新建独立 bucket `pheromoneai-uploads`**（与 `pheromoneai-skills` 隔离，避免 skill 内容暴露风险）。配置加 `uploads_bucket`，复用 `NewMinIOStore` 的 `AutoCreate` 逻辑。
- **avatar 字段校验放宽**：`ValidateAvatar`（`team/types.go:79-93`、`agent/types.go:222-232`）允许 http(s) URL **或** `/api/uploads/` 开头相对路径。`AvatarMaxLen=512` 够用。

**前端新增**：
- `<AvatarUploader>` 组件（`web/src/components/AvatarUploader/`）：props `value`/`onChange`/`shape`（circle/square）/`size`。交互：当前头像 + 右下角"+"覆盖层 → 文件选择 → 上传 loading → `onChange(url)`。调 `POST /api/uploads`。
- 替换点：Team `CreateTeamModal` + `TeamSettings`、Agent `AgentNew` + `ConfigTab`、用户头像（用户设置页 `/settings`，见 §3.5）。
- 用户头像优先级：自定义上传 > GitHub OAuth 头像。

**附带修复**：Team `updateTeam`（`internal/team/handler/handler.go:243-279`）补 `isUniqueViolation → ErrTeamNameTaken(409)` 转换（create 有、update 缺），让改名重名返回友好 409。

### 3.5 用户设置页

顶栏头像 dropdown 的"设置"项进入用户设置页（`/settings`，新建，hideInMenu），集中管理当前用户资料（合并"换头像"和"设密码"）：

- **更换头像**：`<AvatarUploader>` → `PATCH /api/auth/me` 的 `avatar` 字段 → 刷新 `initialState.currentUser.avatar_url`。用户头像优先级：自定义上传 > GitHub OAuth。
- **设置/修改用户名和密码**：填用户名（唯一校验，重名 409 `username_taken`）+ 密码 → `PATCH /api/auth/me` 的 `username`+`password` 字段。设完即可用密码登录。已设用户名时回显当前用户名。
- **修改显示名**：`PATCH /api/auth/me` 的 `display_name`。

本次不做：用户名密码直接注册（建号仍走 GitHub OAuth）、忘记密码邮件重置。

## 4. 架构与数据流

```
登录页
  ├─ 密码登录 → POST /api/auth/login → 按 username 查 user → bcrypt 校验 → 签 JWT → AuthCallback
  └─ GitHub OAuth → /api/auth/github/start → callback → 签 JWT → AuthCallback
  （同一 user 两种登录方式：username/password_hash 可空，GitHub 用户设密后即可密码登录）

用户设置页 /settings
  ├─ 换头像 → <AvatarUploader> → POST /api/uploads → PATCH /api/auth/me(avatar)
  ├─ 设用户名+密码 → PATCH /api/auth/me(username+password) → bcrypt 写 password_hash
  └─ 改显示名 → PATCH /api/auth/me(display_name)

主框架（ProLayout）
  ├─ menu.request → GET /api/teams → 工作空间切换器 + 当前 tid 子导航
  └─ 路由 /teams/:tid/{overview,agents,models,members,usage,settings}

头像上传
  └─ <AvatarUploader> → POST /api/uploads → MinIO(pheromoneai-uploads) → 返回 /api/uploads/{key}
     └─ Team/Agent/用户 avatar 字段存该路径

用量页
  └─ GET /api/teams/:tid/usage → 后端聚合 team 下 agents 的 runs+quota → 前端图表
```

## 5. 错误处理

- 登录：401 `invalid_credentials`（不区分用户不存在/密码错/未设密码）、429 限流（复用现有）。
- 设用户名重名：409 `username_taken`。
- 上传：415 非 image、413 超 2MB、400 无 file 字段。
- 改名重名：409 `team_name_taken`（补 updateTeam 转换）。
- 用量聚合：team 无 agents 返回空结构非 404。

## 6. 测试

- 后端：`/api/auth/login`（正确/错误密码/不存在用户）、`/api/uploads`（类型/大小/正常）、`/api/uploads/{key}`（读取/缓存头）、`PATCH /api/auth/me`、`GET /api/teams/:tid/usage`（聚合正确性）、updateTeam 重名 409。集成测试用 testcontainers（pg + MinIO + Redis）。
- 前端：Login 密码表单提交/GitHub 跳转、menu.request 动态菜单、各 Team 子页路由、AvatarUploader 上传交互、表单高级折叠。typecheck + lint + build 全过。

## 7. SSD 拆分建议（前后端并行）

设计文档批准后拆为多 SSD，前后端可并行：

1. **后端·密码登录**：migration 0015（`username` UNIQUE NULL + `password_hash`）+ `POST /api/auth/login` + bcrypt + User 结构扩展。
2. **后端·上传接口**：`POST /api/uploads` + `GET /api/uploads/{key}` + 独立 bucket + avatar 校验放宽。
3. **后端·用量聚合**：`GET /api/teams/:tid/usage` + store team 聚合方法。
4. **后端·用户资料 + misc**：`PATCH /api/auth/me`（username/password/display_name/avatar，含设密、username 唯一 409）+ updateTeam 409 修复。
5. **前端·登录页**：Login 重写 + 密码表单接线 + Alert 全仓清理 + 滚动条修复。
6. **前端·工作空间菜单 + 路由**：routes.ts 重构 + 6 个 Team 子页 + menu.request + TeamDetail 废弃。
7. **前端·表单精简**：`<AdvancedSection>` + AgentNew/AddModelForm/CreateTeamModal/编辑页折叠。
8. **前端·AvatarUploader**：组件 + Team/Agent 头像替换点。
9. **前端·用户设置页**：`/settings` 页（换头像 + 设用户名密码 + 改显示名）。

依赖：前端 5 依赖后端 1；前端 6 依赖后端 3（用量页）；前端 8 依赖后端 2；前端 9 依赖后端 2+4；前端 7 独立；后端 1/2/3/4 互相独立可并行。
