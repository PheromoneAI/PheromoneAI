/**
 * 路由表。
 *
 * @doc https://umijs.org/docs/guides/routes
 *
 * 约定（见 openspec/changes/redesign-topnav-hub-review/specs/web-frontend/spec.md）：
 * - /login / /auth/callback 独立页（layout: false，不走 ProLayout）
 * - 顶部一级 3 项由本表驱动：团队 / Skill Hub / MCP Hub
 * - 团队子页（/teams/:tid/*）全部 hideInMenu，侧栏由 app.tsx 的 menuRender
 *   自定义「工作空间侧栏」渲染（团队切换器 + 6 项导航），不进 ProLayout 菜单
 * - /admin/* 仅 is_platform_admin（access: canPlatformAdmin），hideInMenu
 *   靠头像左侧入口进入
 * - /settings 占位（由 redesign-web-forms-and-avatar 实现）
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
  // === 顶部一级 3 项 ===
  {
    name: '团队',
    path: '/teams',
    icon: 'TeamOutlined',
    component: './Teams',
  },
  {
    name: 'Skill Hub',
    path: '/skills',
    icon: 'ThunderboltOutlined',
    component: './Hub/Skills',
  },
  {
    name: 'MCP Hub',
    path: '/mcp-servers',
    icon: 'CloudServerOutlined',
    component: './Hub/MCPServers',
  },
  // === 团队子页（全部 hideInMenu，侧栏由 menuRender 自定义）===
  {
    path: '/teams/:tid',
    redirect: '/teams/:tid/overview',
    hideInMenu: true,
  },
  {
    name: '团队概览',
    path: '/teams/:tid/overview',
    component: './Teams/TeamOverview',
    hideInMenu: true,
  },
  {
    name: 'Team Agents',
    path: '/teams/:tid/agents',
    component: './Teams/TeamAgents',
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
    name: 'Team 用量',
    path: '/teams/:tid/usage',
    component: './Teams/TeamUsage',
    hideInMenu: true,
  },
  {
    name: 'Team 设置',
    path: '/teams/:tid/settings',
    component: './Teams/TeamSettings',
    hideInMenu: true,
  },
  {
    name: '新建 Agent',
    path: '/teams/:tid/agents/new',
    component: './agents/AgentNew',
    hideInMenu: true,
  },
  // === Agent 详情（按 name，嵌套在 team 下）===
  {
    name: 'Agent 详情',
    path: '/teams/:tid/agents/:name',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 配置',
    path: '/teams/:tid/agents/:name/config',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 测试',
    path: '/teams/:tid/agents/:name/test',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent API',
    path: '/teams/:tid/agents/:name/api',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 日志',
    path: '/teams/:tid/agents/:name/logs',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 评估',
    path: '/teams/:tid/agents/:name/eval',
    component: './agents/AgentDetail',
    hideInMenu: true,
  },
  {
    name: 'Agent 设置',
    path: '/teams/:tid/agents/:name/settings',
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
  // 父路由 /teams/:tid/agents/:name 详情框架由 add-web-agent-detail-tabs 接管，
  // eval 子页独立挂载，9.2 合并后共存（不同 path 段无冲突）。
  {
    name: '评估场景',
    path: '/teams/:tid/agents/:name/eval/scenarios',
    component: './agents/eval/ScenarioList',
    hideInMenu: true,
  },
  {
    name: '新建场景',
    path: '/teams/:tid/agents/:name/eval/scenarios/new',
    component: './agents/eval/ScenarioEditor',
    hideInMenu: true,
  },
  {
    name: '编辑场景',
    path: '/teams/:tid/agents/:name/eval/scenarios/:sid',
    component: './agents/eval/ScenarioEditor',
    hideInMenu: true,
  },
  {
    name: '评估运行',
    path: '/teams/:tid/agents/:name/eval/runs/:rid',
    component: './agents/eval/RunDetail',
    hideInMenu: true,
  },
  {
    name: '评估对比',
    path: '/teams/:tid/agents/:name/eval/compare',
    component: './agents/eval/Compare',
    hideInMenu: true,
  },
  {
    name: '评估模板',
    path: '/teams/:tid/agents/:name/eval/templates',
    component: './agents/eval/Templates',
    hideInMenu: true,
  },
  // 分享报告页：独立公开路由，无 ProLayout / 无 JWT（token 在 URL，密码二次验证）
  {
    path: '/share/eval/:token',
    layout: false,
    component: './share/EvalReport',
  },
  // === Admin 控制台（仅 is_platform_admin，hideInMenu，头像左侧入口进入）===
  {
    path: '/admin',
    redirect: '/admin/teams',
    hideInMenu: true,
  },
  {
    name: 'Admin Teams',
    path: '/admin/teams',
    icon: 'SafetyCertificateOutlined',
    access: 'canPlatformAdmin',
    component: './admin/AdminTeams',
    hideInMenu: true,
  },
  {
    name: 'Admin 用户',
    path: '/admin/users',
    access: 'canPlatformAdmin',
    component: './admin/AdminUsers',
    hideInMenu: true,
  },
  {
    name: 'Admin Skills',
    path: '/admin/skills',
    access: 'canPlatformAdmin',
    component: './admin/AdminSkills',
    hideInMenu: true,
  },
  {
    name: 'Admin MCPs',
    path: '/admin/mcp-servers',
    access: 'canPlatformAdmin',
    component: './admin/AdminMCPs',
    hideInMenu: true,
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
