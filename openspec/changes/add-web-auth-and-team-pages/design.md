# Design Decisions

## 服务端态库选择

`web-frontend` spec 提到 Zustand + TanStack Query。但 Umi 4 (@umijs/max) 内置 `model` 与 `request`，对中后台已够。

**采纳**：

| 用途 | 库 |
|------|------|
| 服务端态（API 数据） | TanStack Query v5（spec 已选） |
| 客户端态（user / theme / current team） | Umi `model`（替代 Zustand） |
| HTTP 请求 | Umi `request`（axios 包装） |

理由：

- @umijs/max 已带 `model` + `request`，无需引入 Zustand
- TanStack Query 与 axios 互不冲突
- spec 中 Zustand 部分调整为 Umi model（功能等价，社区主流）

## 路由 access 控制

Umi 4 提供 `access.ts` 全局 access function：

```typescript
export default function access(initialState) {
  const { user } = initialState ?? {};
  return {
    platform_admin: !!user?.is_platform_admin,
    canEditTeam: (team_id) => myTeamRole(team_id) in ['owner','admin'],
  };
}
```

`/admin/*` 路由配置 `access: 'platform_admin'`，未通过自动跳 403 页。

ProLayout 菜单根据 access 自动隐藏不可见项。

## OIDC 回调实现

后端 `/api/auth/github/callback` 处理 OAuth code，签发 JWT 后**重定向**到 `/auth/callback?token=<jwt>`。

前端：

```typescript
// AuthCallback.tsx
const token = searchParams.get('token');
useAuthStore.setAuth(token);  // 持久化 localStorage
fetch('/api/auth/me') ...     // 拿 user info
fetch('/api/onboarding')      // 决定跳转
  -> has_team ? '/teams' : '/onboarding'
```

不在 URL 中直接传 JWT 风险：

- token 泄露到 referrer / 历史记录
- 但 OIDC 流程要求重定向回带 token

权衡：

- v0.1 接受此风险（内部使用、HTTPS）
- v0.2 可改为 httpOnly cookie + 前端调 /api/auth/me 不依赖 URL token

## CreateTeamModal vs DrawerForm

| 选择 | 取舍 |
|------|------|
| ModalForm | 字段少，弹窗即可 |
| DrawerForm | 字段多 / 含编辑器 |

**采纳**：Modal（Team 字段简单）。AddModelForm 用 Drawer（含 API Key、Provider 选择、默认参数等多字段）。

## ProList vs ProTable

| 用途 | 选择 |
|------|------|
| Team / Agent 列表（卡片） | ProList |
| 成员 / 模型 / 日志 | ProTable |

ProList 适合视觉化展示，每项独立卡片；ProTable 适合密集数据。

## 状态徽章配色

| 状态 | 颜色 |
|------|------|
| draft | gray（默认 antd） |
| published | green |
| disabled | orange（warning） |
| archived | purple-gray |

不用 Tag dot 模式（dot 视觉重量轻，徽章感不强）。用 Tag + 文字。

## API Key 输入处理

`AddModelForm` 的 api_key 字段：

- 类型 password
- placeholder "sk-..."
- tooltip "仅本次输入有效，加密存储后不可查看"
- 提交后 form.resetFields(['api_key'])（避免误展示历史输入）

修改模型时 api_key 字段：

- 标签改为 "重置 API Key"
- 留空不修改
- 输入非空则覆盖

## 移动端兼容

| 屏幕 | 行为 |
|------|------|
| > 1280px | 完整 Pro Layout + 侧边栏 |
| 1024-1280px | Pro Layout 折叠侧边栏 |
| 768-1024px | 单栏 + 抽屉菜单 |
| < 768px | 卡片堆叠，主功能仍可用 |

不专门做移动 H5 视图。重点保证 1280px+ 桌面体验。

## 错误信息策略

| 错误类型 | 处理 |
|---------|------|
| 401 unauthorized | message.error("登录已过期") + 跳 /login |
| 4xx 业务错误 | message.error(response.message) |
| 5xx 服务端错误 | message.error("服务器繁忙，请稍后重试") |
| 网络错误 | message.error("网络异常，请检查连接") |

`Umi request` 拦截器统一处理，不在每个 mutation onError 重复写。

## 文案规范

按 spec：

- 不用 emoji
- 优先短句（"创建 Team" 不"创建一个新的 Team"）
- 错误信息明确（"模型 X 已被禁用" 不"出错了"）
- 数字带单位（"100 次/小时"）

文案集中在 `locales/zh-CN.ts`，便于 v0.2 翻译。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| Zustand | Umi model 已够 |
| react-i18next | v0.2 |
| dayjs locale | AntD 自带 zhCN |
| classnames | tailwind 风格无意义 |
| polished | 颜色操作不复杂 |
