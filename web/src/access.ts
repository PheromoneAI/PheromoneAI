/**
 * 权限定义（Umi access 插件）。
 *
 * @doc https://umijs.org/docs/max/access#access
 *
 * 路由配置中通过 access: 'canXxx' 声明，未通过 Umi 自动渲染 403。
 * 权限点依据 currentUser（getInitialState 拉取的 /api/auth/me）计算。
 */
export default function access(initialState: { currentUser?: API.CurrentUser }) {
  const { currentUser } = initialState ?? {};
  return {
    /** 平台管理员：跨 Team 视图 / 指派 Owner */
    canPlatformAdmin: !!currentUser?.is_platform_admin,
    /** 当前用户在该 Team 是否 owner/admin（route 上挂 teamRole） */
    canEditTeam: (route: { teamRole?: string } = {}) =>
      ['owner', 'admin'].includes(route.teamRole ?? ''),
    /** 当前用户在该 Agent 是否 admin/write（route 上挂 agentRole） */
    canEditAgent: (route: { agentRole?: string } = {}) =>
      ['admin', 'write'].includes(route.agentRole ?? ''),
  };
}
