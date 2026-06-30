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
    name: '新建 Agent',
    path: '/teams/:tid/agents/new',
    component: './agents/AgentNew',
    hideInMenu: true,
  },
  {
    name: 'Agent 详情',
    path: '/agents/:name',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 配置',
    path: '/agents/:name/config',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 测试',
    path: '/agents/:name/test',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent API',
    path: '/agents/:name/api',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 日志',
    path: '/agents/:name/logs',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 评估',
    path: '/agents/:name/eval',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 设置',
    path: '/agents/:name/settings',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: '引导',
    path: '/onboarding',
    component: './Onboarding',
    hideInMenu: true,
  },
  {
    name: '设置',
    path: '/settings',
    component: './Settings',
    hideInMenu: true,
  },
  // --- 评估面板（add-web-eval-panel）---
  // 鉴权由后端 RequireAgentRole(read/write/admin) 兜底；前端不挂 access。
  // 父路由 /agents/:name 详情框架由 add-web-agent-detail-tabs 接管，
  // eval 子页独立挂载，9.2 合并后共存（不同 path 段无冲突）。
  {
    name: '评估场景',
    path: '/agents/:name/eval/scenarios',
    component: './agents/eval/ScenarioList',
    hideInMenu: true,
  },
  {
    name: '新建场景',
    path: '/agents/:name/eval/scenarios/new',
    component: './agents/eval/ScenarioEditor',
    hideInMenu: true,
  },
  {
    name: '编辑场景',
    path: '/agents/:name/eval/scenarios/:sid',
    component: './agents/eval/ScenarioEditor',
    hideInMenu: true,
  },
  {
    name: '评估运行',
    path: '/agents/:name/eval/runs/:rid',
    component: './agents/eval/RunDetail',
    hideInMenu: true,
  },
  {
    name: '评估对比',
    path: '/agents/:name/eval/compare',
    component: './agents/eval/Compare',
    hideInMenu: true,
  },
  {
    name: '评估模板',
    path: '/agents/:name/eval/templates',
    component: './agents/eval/Templates',
    hideInMenu: true,
  },
  // 分享报告页：独立公开路由，无 ProLayout / 无 JWT（token 在 URL，密码二次验证）
  {
    path: '/share/eval/:token',
    layout: false,
    component: './share/EvalReport',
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
