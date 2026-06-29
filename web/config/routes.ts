/**
 * 路由表。
 *
 * @doc https://umijs.org/docs/guides/routes
 *
 * 约定：
 * - /login / /auth/callback 独立页（layout: false，不走 ProLayout）
 * - 业务路由统一挂在 '/' 下，layout 由 app.tsx 的 layout 函数注入
 * - 需鉴权的路由声明 access 字段，未通过自动 403
 *
 * 路由归属（见 openspec/ARCHITECTURE.md）：前端只调 admin:8080 的 /api/*。
 */
export default [
  {
    path: '/login',
    layout: false,
    component: './Login',
  },
  {
    path: '/auth/callback',
    layout: false,
    component: './AuthCallback',
  },
  {
    path: '/',
    redirect: '/teams',
  },
  {
    name: '团队',
    path: '/teams',
    icon: 'TeamOutlined',
    component: './Teams',
  },
  {
    name: 'Team 详情',
    path: '/teams/:tid',
    component: './Teams/TeamDetail',
    hideInMenu: true,
  },
  {
    name: '成员管理',
    path: '/teams/:tid/members',
    component: './Teams/TeamMembers',
    hideInMenu: true,
  },
  {
    name: '模型管理',
    path: '/teams/:tid/models',
    component: './Teams/TeamModels',
    hideInMenu: true,
  },
  {
    name: '引导',
    path: '/onboarding',
    component: './Onboarding',
    hideInMenu: true,
  },
  {
    name: '平台管理',
    path: '/admin/teams',
    icon: 'SafetyCertificateOutlined',
    access: 'canPlatformAdmin',
    component: './admin/AdminTeams',
  },
  {
    path: '/403',
    component: './403',
    hideInMenu: true,
  },
  {
    path: '*',
    component: './404',
    hideInMenu: true,
  },
];
