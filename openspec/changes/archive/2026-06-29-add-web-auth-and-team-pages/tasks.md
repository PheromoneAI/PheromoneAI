# Tasks

## 1. 路由与 access 配置

- [x] 1.1 `web/config/routes.ts` 新增路由：
  - `/login` → Login
  - `/auth/callback` → AuthCallback
  - `/onboarding` → Onboarding（需登录但不需 Team）
  - `/teams` → TeamList
  - `/teams/:tid` → TeamDetail
  - `/teams/:tid/members` → TeamMembers
  - `/teams/:tid/models` → TeamModels
  - `/admin/teams` → AdminTeams (access: canPlatformAdmin，骨架已确立命名)
- [x] 1.2 `web/src/access.ts` 定义 access function：
  - `canPlatformAdmin: !!currentUser?.is_platform_admin`（骨架已定义，沿用）
  - Team 角色动态判断在组件内 useQuery 拿 role（spec: 不通过全局 access function）
- [x] 1.3 ProLayout 菜单按 access 过滤（Umi access 插件内置：未通过项自动隐藏）

## 2. AntD theme token

- [x] 2.1 theme token 在 `config/theme.ts`（antdTheme）+ `.umirc.ts` antd.configProvider 注入（骨架已落地：colorPrimary #1677FF / colorSuccess #22C55E / colorWarning #F59E0B / colorError #EF4444 / borderRadius 6 / 中文字体栈）+ app.tsx layout 复用 defaultSettings
- [x] 2.2 全局样式 `web/src/global.less`（骨架已落地：背景 #F5F7FA、卡片 border #EBEEF5、Table middle、不引 Inter）

## 3. Login 页

- [x] 3.1 `web/src/pages/Login.tsx`：
  - 居中卡片
  - 标题"pheromoneai"
  - 副标题"团队 AI Agent 孵化平台"
  - "使用 GitHub 登录"按钮（图标 + 文字）
  - 点击调用 `window.location.href = '/api/auth/github/start'`
  - 已登录时自动跳 `/teams`

## 4. AuthCallback 页

- [x] 4.1 `web/src/pages/AuthCallback.tsx`：
  - 路径含 query `?token=<jwt>` 或 cookie 已被后端写入
  - 提取 token → 调 useAuthStore.setAuth(token)
  - 调 `GET /api/auth/me` 拿 user 写 initialState
  - 调 `GET /api/onboarding` 决定跳 `/teams` 或 `/onboarding`
  - 显示 Spin 加载态

## 5. Onboarding 页

- [x] 5.1 `web/src/pages/Onboarding.tsx`：
  - 居中卡片
  - 两个大块：
    - 「创建你的第一个 Team」按钮 + 简短描述
    - 「等待邀请」说明（"联系你的同事或管理员把你加入 Team"）
  - 「创建」点击打开 CreateTeamModal
  - 创建成功后跳 `/teams/{new_tid}`

## 6. CreateTeamModal

- [x] 6.1 `src/components/team/CreateTeamModal.tsx`（ProForm.ModalForm）：
  - 字段：name (必填, max 128), description (可选), avatar URL (可选)
  - tooltip: "name 是 Team 的显示名称，可后续修改"
  - 提交调 useCreateTeam mutation
  - 成功后 message.success + 关闭弹窗

## 7. TeamList 页

- [x] 7.1 `web/src/pages/teams/TeamList.tsx`（实现于 src/pages/Teams/index.tsx，路由 ./Teams）：
  - ProPageContainer + ProList 卡片
  - 数据源：useTeamList (调 GET /api/teams)
  - 卡片字段：name、avatar、role 徽章、member_count、agent_count、updated_at
  - 顶部「创建 Team」按钮
  - 点击卡片跳 `/teams/{team_id}`
- [x] 7.2 ProList renderItem 用 TeamCard 组件

## 8. TeamCard 组件

- [x] 8.1 `src/components/team/TeamCard.tsx`：
  - Card hoverable
  - Avatar + 名称
  - 角色 Tag（owner=蓝 / admin=绿 / member=灰）
  - 副标题：description（max 60 字截断）
  - 底部：「{member_count} 成员 · {agent_count} Agents」
  - 操作下拉（owner/admin 可见）：成员管理 / 模型管理 / 设置

## 9. TeamDetail 页

- [x] 9.1 `web/src/pages/teams/TeamDetail.tsx`：
  - ProPageContainer 含 Tab：「Agent」「成员」「模型」「设置」
  - 默认 Tab = Agent
  - Agent Tab：
    - 顶部「创建 Agent」按钮（跳 `/agents/new?team_id=...`，由 add-web-agent-detail-tabs 接管）
    - ProList 卡片（同 AgentCard 组件）
    - 数据源：GET /api/teams/{tid}/agents（Phase 5 后真实数据；本 proposal 处于 add-team-management 占位返回空时显示「该 Team 暂无 Agent」）

## 10. AgentCard 组件

- [x] 10.1 `src/components/agent/AgentCard.tsx`：
  - Card hoverable
  - 状态徽章（draft 灰 / published 绿 / disabled 黄 / archived 紫灰）
  - 可见性 Tag（Private 灰 / Public 蓝）
  - 名称 + description
  - 底部：调用统计占位（"今日调用 0 次"）
  - 操作菜单：编辑 / 复制 / 删除

## 11. TeamMembers 页

- [x] 11.1 `web/src/pages/teams/TeamMembers.tsx`：
  - ProTable
  - 列：login + avatar、role 下拉（owner/admin 可改）、joined_at、操作（移除）
  - 顶部「添加成员」按钮
- [x] 11.2 AddMemberModal：
  - user_id 输入框 + role 下拉
  - 提示「user_id 形如 u_xxxx，从用户登录信息获取」（v0.2 改为搜索框）

## 12. TeamModels 页

- [x] 12.1 `web/src/pages/teams/TeamModels.tsx`：
  - ProTable
  - 列：name、provider、model_name、status、api_key_preview、default_max_tokens、操作
  - 顶部「添加模型」按钮
- [x] 12.2 AddModelForm (DrawerForm)：
  - 字段：name、provider（下拉 anthropic/openai/qwen）、model_name、api_base_url、api_key（密码框）、默认参数
  - tooltip 关键字段：
    - api_key: "API Key 加密存储，仅创建时输入一次"
    - rate_limit_per_min: "可选，每分钟最多调用次数"
  - 提交调 POST /api/teams/{tid}/models
  - 成功后 message.success "模型添加成功"

## 13. AdminTeams 页

- [x] 13.1 `web/src/pages/admin/AdminTeams.tsx`：
  - access: canPlatformAdmin（路由层）
  - ProTable
  - 列：team_id、name、description、member_count、agent_count、created_at、操作
  - 顶部搜索（q + include_deleted 开关）
  - 操作：「指派 Owner」（POST /api/admin/teams/{tid}/owner）

## 14. 服务端态 hooks

- [x] 14.1 `src/services/api/team.ts`：
```typescript
import { useQuery, useMutation } from '@tanstack/react-query';

export function useTeamList()
export function useTeamDetail(tid)
export function useCreateTeam()
export function useUpdateTeam(tid)
export function useDeleteTeam(tid)
```
- [x] 14.2 同样 teamMember.ts / teamModel.ts / onboarding.ts
- [x] 14.3 invalidate cache：写操作完成后 invalidateQueries(['teams']) 等

## 15. HTTP 客户端

- [x] 15.1 `web/src/services/request.ts` + `src/app.tsx`（Umi `request` 配置，骨架已落地）：
  - 自动注入 JWT（requestInterceptors）
  - 401 → 清 token + 跳 /login（responseInterceptors）
  - 4xx/5xx → 通用 message.error(message)（errorConfig.errorHandler）
  - 注意 SSE 端点（add-web-agent-detail-tabs）不走 request（useSSE 用原生 EventSource）

## 16. 国际化（简化）

- [x] 16.1 v0.1 中文写死（按 spec 偏好系统中文字体 + 国内审美）
- [x] 16.2 文案常量集中在 `src/locales/zh-CN.ts`（仅常量，不引 i18n 库）

## 17. 测试

- [x] 17.1 unit test：
  - TeamCard 渲染各 role / 状态徽章
  - AgentCard 状态切换
  - CreateTeamModal 字段校验
- [x] 17.2 页面集成测试（TeamList mock hook 渲染卡片，等价 msw 意图；项目未引入 msw，用 vi.mock service hooks 覆盖）

## 18. E2E（可选）

- [ ] 18.1 Playwright（v0.1 未引入 Playwright；用单元 + 组件集成测试覆盖，E2E 留待后续 proposal）：
  - login → onboarding（无 Team） → 创建 Team → TeamDetail
  - login → TeamList（多 Team）→ 进入某 Team → 添加成员 → 添加模型

## 19. 文档

- [x] 19.1 docs/web/development.md：本地启动 + mock 后端
- [x] 19.2 docs/web/i18n.md：中文文案规范
