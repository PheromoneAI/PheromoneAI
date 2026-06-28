/**
 * 路由表（占位，业务页由后续 web proposal 增量添加）。
 *
 * @doc https://umijs.org/docs/guides/routes
 *
 * 约定：
 * - /login 独立页（layout: false，不走 ProLayout）
 * - 业务路由统一挂在 '/' 下，layout 由 app.tsx 的 layout 函数注入
 * - 需鉴权的路由声明 access 字段，未通过自动 403
 */
export default [
  {
    path: '/login',
    layout: false,
    component: './Login',
  },
  {
    path: '/',
    redirect: '/teams',
  },
  {
    path: '/teams',
    name: '团队',
    icon: 'TeamOutlined',
    access: 'canPlatformAdmin',
    component: './Teams',
  },
  {
    path: '/403',
    component: './403',
  },
  {
    path: '*',
    component: './404',
  },
];
